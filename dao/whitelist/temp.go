package whitelist

import (
	"time"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
)

// AddTemp persists a temporary whitelist CIDR grant with an expiry timestamp.
func AddTemp(proxyID uint, cidr string, expiresAt time.Time) (*model.TempWhitelistEntry, error) {
	entry := &model.TempWhitelistEntry{
		ProxyID:   proxyID,
		CIDR:      cidr,
		ExpiresAt: expiresAt,
	}
	if err := dao.DefaultStore().DB().Create(entry).Error; err != nil {
		return nil, err
	}
	return entry, nil
}

// ListTempByProxy returns all active (non-expired) temporary entries for a proxy.
func ListTempByProxy(proxyID uint, now time.Time) ([]*model.TempWhitelistEntry, error) {
	var out []*model.TempWhitelistEntry
	err := dao.DefaultStore().DB().
		Model(&model.TempWhitelistEntry{}).
		Where("proxy_id = ? AND expires_at > ?", proxyID, now).
		Order("expires_at asc").
		Find(&out).Error
	return out, err
}

// ListExpiredTemp returns all temporary whitelist entries that have expired.
func ListExpiredTemp(now time.Time) ([]*model.TempWhitelistEntry, error) {
	var out []*model.TempWhitelistEntry
	err := dao.DefaultStore().DB().
		Model(&model.TempWhitelistEntry{}).
		Where("expires_at <= ?", now).
		Find(&out).Error
	return out, err
}

// DeleteTemp permanently removes a temporary whitelist entry by ID.
func DeleteTemp(id uint) error {
	return dao.DefaultStore().DB().Unscoped().Delete(&model.TempWhitelistEntry{}, id).Error
}
