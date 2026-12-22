package config

import (
	"path/filepath"
	"testing"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
)

func TestProxyConfigCRUD(t *testing.T) {
	t.Setenv("ANYWHERE_DB_DSN", filepath.Join(t.TempDir(), "cfg.db"))
	dao.Init(model.GetPersistModels())
	defer dao.Close()

	cfg, err := model.NewProxyConfig("alice", "z1", 8080, "127.0.0.1:80", false, "", model.ListenTypeTCP)
	if err != nil {
		t.Fatalf("NewProxyConfig: %v", err)
	}
	if err := Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if cfg.ID == 0 {
		t.Fatal("expected non-zero ID after Save")
	}

	exists, err := IsExist("alice", "z1", 8080)
	if err != nil || !exists {
		t.Fatalf("IsExist = (%v, %v), want (true, nil)", exists, err)
	}

	got, err := Get("alice", "z1", 8080, "127.0.0.1:80")
	if err != nil || got.ID != cfg.ID {
		t.Fatalf("Get = (%+v, %v)", got, err)
	}
	byID, err := GetById(int64(cfg.ID))
	if err != nil || byID.LocalAddr != "127.0.0.1:80" {
		t.Fatalf("GetById = (%+v, %v)", byID, err)
	}

	if err := Update(&model.ProxyConfig{
		UserName:      "alice",
		ZoneName:      "z1",
		RemotePort:    8080,
		LocalAddr:     "127.0.0.1:80",
		IsWhiteListOn: true,
		WhiteCidrList: "10.0.0.0/8",
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	updated, err := GetById(int64(cfg.ID))
	if err != nil || !updated.IsWhiteListOn || updated.WhiteCidrList != "10.0.0.0/8" {
		t.Fatalf("unexpected updated config: (%+v, %v)", updated, err)
	}

	var zoneCount int
	if err := IteratorByZone("alice", "z1", func(c *model.ProxyConfig) { zoneCount++ }); err != nil || zoneCount != 1 {
		t.Fatalf("IteratorByZone count=%d err=%v", zoneCount, err)
	}
	var total int
	if err := Iterator(func(c *model.ProxyConfig) { total++ }); err != nil || total != 1 {
		t.Fatalf("Iterator total=%d err=%v", total, err)
	}

	if err := UpdateRemark(cfg.ID, "prod-ssh"); err != nil {
		t.Fatalf("UpdateRemark: %v", err)
	}
	if err := UpdateEnabled(cfg.ID, false); err != nil {
		t.Fatalf("UpdateEnabled: %v", err)
	}
	reloaded, err := GetById(int64(cfg.ID))
	if err != nil || reloaded.Remark != "prod-ssh" || reloaded.IsEnabled() {
		t.Fatalf("unexpected reloaded config: (%+v, %v)", reloaded, err)
	}

	if err := RemoveByKey("alice", "z1", 8080, "127.0.0.1:80"); err != nil {
		t.Fatalf("RemoveByKey: %v", err)
	}
	exists, err = IsExist("alice", "z1", 8080)
	if err != nil || exists {
		t.Fatalf("expected removed config, IsExist=(%v, %v)", exists, err)
	}
}
