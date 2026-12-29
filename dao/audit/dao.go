package audit

import (
	"time"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
)

// Record persists a control-plane audit log entry.
func Record(entry *model.AuditLog) error {
	if entry == nil || dao.DefaultStore().DB() == nil {
		return nil
	}
	return dao.DefaultStore().DB().Create(entry).Error
}

// List returns the most recent audit log entries (up to limit).
// When userName is non-empty, results are scoped to that user.
func List(userName string, limit int) ([]*model.AuditLog, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	var out []*model.AuditLog
	q := dao.DefaultStore().DB().Model(&model.AuditLog{}).Order("id desc").Limit(limit)
	if userName != "" {
		q = q.Where("user_name = ?", userName)
	}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// CleanupOlderThan removes audit records older than cutoff.
func CleanupOlderThan(cutoff time.Time) error {
	return dao.DefaultStore().DB().Unscoped().Where("created_at < ?", cutoff).Delete(&model.AuditLog{}).Error
}
