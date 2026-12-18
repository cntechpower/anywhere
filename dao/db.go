package dao

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/cntechpower/anywhere/internal/log"
)

var (
	persistDB *gorm.DB
	sqlDB     *sql.DB
	header    *log.Header
)

// Init opens the persistent SQLite database and runs migrations.
// Kept for compatibility with existing callers/tests; new code should use InitE.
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
	if err := initGorm(persistModels); err != nil {
		return err
	}
	header.Infof("GORM init finish")
	return nil
}

func initGorm(persistModels []interface{}) error {
	if len(persistModels) == 0 {
		return nil
	}
	var err error
	dsn := os.Getenv("ANYWHERE_DB_DSN")
	if dsn == "" {
		dsn = "proxy.db?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL"
	}
	persistDB, err = gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	sqlDB, err = persistDB.DB()
	if err != nil {
		return fmt.Errorf("get sql.DB: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := persistDB.AutoMigrate(persistModels...); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	return nil
}

func Close() {
	if sqlDB != nil {
		_ = sqlDB.Close()
	}
}

// Ping verifies the underlying SQLite connection is reachable.
func Ping(ctx context.Context) error {
	if sqlDB == nil {
		return nil
	}
	return sqlDB.PingContext(ctx)
}

func PersistDB() *gorm.DB {
	if persistDB == nil {
		panic("PersistDB is not init")
	}
	return persistDB
}
