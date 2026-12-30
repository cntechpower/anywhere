package dao

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync/atomic"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/cntechpower/anywhere/internal/log"
)

// Store wraps an injectable GORM/SQLite database handle so callers and tests
// can manage database lifecycles explicitly without relying on global state.
type Store struct {
	db    *gorm.DB
	sqlDB *sql.DB
}

func (s *Store) DB() *gorm.DB {
	if s == nil {
		return nil
	}
	return s.db
}

func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.sqlDB == nil {
		return nil
	}
	return s.sqlDB.PingContext(ctx)
}

func (s *Store) Close() error {
	if s == nil || s.sqlDB == nil {
		return nil
	}
	return s.sqlDB.Close()
}

// DialectorFunc constructs a GORM dialector for the given DSN.
type DialectorFunc func(dsn string) gorm.Dialector

var dialectors = map[string]DialectorFunc{
	"sqlite": func(dsn string) gorm.Dialector {
		if dsn == "" {
			dsn = "proxy.db?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL"
		}
		return sqlite.Open(dsn)
	},
}

// RegisterDialector registers an optional external database driver (e.g.
// "postgres") without adding heavy driver dependencies to the default SQLite build.
func RegisterDialector(name string, fn DialectorFunc) {
	if name != "" && fn != nil {
		dialectors[name] = fn
	}
}

// OpenStore opens a SQLite store at dsn and runs AutoMigrate for persistModels.
func OpenStore(dsn string, persistModels []interface{}) (*Store, error) {
	return OpenStoreWithDriver("sqlite", dsn, persistModels)
}

// OpenStoreWithDriver opens a store using the registered driver name (default "sqlite").
func OpenStoreWithDriver(driver, dsn string, persistModels []interface{}) (*Store, error) {
	if driver == "" {
		driver = "sqlite"
	}
	fn, ok := dialectors[driver]
	if !ok {
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
	db, err := gorm.Open(fn(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	sdb, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql.DB: %w", err)
	}
	if driver == "sqlite" {
		sdb.SetMaxOpenConns(1)
	}
	if len(persistModels) > 0 {
		if err := db.AutoMigrate(persistModels...); err != nil {
			_ = sdb.Close()
			return nil, fmt.Errorf("migrate database: %w", err)
		}
	}
	return &Store{db: db, sqlDB: sdb}, nil
}

var (
	defaultStore atomic.Pointer[Store]
	header       *log.Header
)

// SetDefaultStore replaces the package-level default store used by legacy DAO helpers.
func SetDefaultStore(s *Store) {
	defaultStore.Store(s)
}

// DefaultStore returns the active package-level default store, if initialized.
func DefaultStore() *Store {
	return defaultStore.Load()
}

// Init opens the persistent SQLite database and runs migrations.
// Kept for compatibility with existing callers/tests; new code should use InitE or OpenStore.
func Init(persistModels []interface{}) {
	if err := InitE(persistModels); err != nil {
		panic(err.Error())
	}
}

// InitE opens the persistent SQLite database and runs migrations without panicking.
//
// SQLite has a single writer; MaxOpenConns(1) serializes access and, together
// with WAL + busy_timeout, avoids "database is locked" errors under load.
func InitE(persistModels []interface{}) error {
	header = log.NewHeader("db")
	if len(persistModels) == 0 {
		return nil
	}
	s, err := OpenStoreWithDriver(os.Getenv("ANYWHERE_DB_DRIVER"), os.Getenv("ANYWHERE_DB_DSN"), persistModels)
	if err != nil {
		return err
	}
	defaultStore.Store(s)
	header.Infof("GORM init finish")
	return nil
}

func Close() {
	if s := defaultStore.Swap(nil); s != nil {
		_ = s.Close()
	}
}

// Ping verifies the underlying SQLite connection is reachable.
func Ping(ctx context.Context) error {
	return defaultStore.Load().Ping(ctx)
}

func PersistDB() *gorm.DB {
	return defaultStore.Load().DB()
}
