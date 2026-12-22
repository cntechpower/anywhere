package whitelist

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
)

func TestCleanupOldDenyRecords(t *testing.T) {
	t.Setenv("ANYWHERE_DB_DSN", filepath.Join(t.TempDir(), "wl.db"))
	dao.Init(model.GetPersistModels())
	defer dao.Close()

	old := &model.WhiteListDenyRecord{
		UserName:   "u1",
		ZoneName:   "z1",
		RemotePort: 8080,
		LocalAddr:  "127.0.0.1:80",
		IP:         "1.2.3.4",
	}
	if err := dao.DefaultStore().DB().Create(old).Error; err != nil {
		t.Fatalf("create old: %v", err)
	}
	// Backdate the old record beyond 7 days.
	if err := dao.DefaultStore().DB().Model(old).Update("created_at", time.Now().Add(-10*24*time.Hour)).Error; err != nil {
		t.Fatalf("backdate: %v", err)
	}
	if err := AddWhiteListDenyIp(8080, "u1", "z1", "127.0.0.1:80", "5.6.7.8"); err != nil {
		t.Fatalf("add recent: %v", err)
	}

	deleted, err := CleanupOldDenyRecords(7 * 24 * time.Hour)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("expected 1 deleted row, got %d", deleted)
	}
	remaining, err := GetWhiteListDenyRank(10)
	if err != nil {
		t.Fatalf("rank: %v", err)
	}
	if len(remaining) != 1 || remaining[0].IP != "5.6.7.8" {
		t.Fatalf("unexpected remaining records: %+v", remaining)
	}
}
