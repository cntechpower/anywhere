package whitelist

import (
	"time"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
)

func AddWhiteListDenyIp(remotePort int, userName, zoneName, localAddr, ip string) (err error) {
	r := &model.WhiteListDenyRecord{
		UserName:   userName,
		ZoneName:   zoneName,
		RemotePort: remotePort,
		LocalAddr:  localAddr,
		IP:         ip,
	}
	err = dao.DefaultStore().DB().Save(r).Error
	return
}

func GetWhiteListDenyRank(limit int) (details []*model.WhiteListDenyRecord, err error) {
	details = make([]*model.WhiteListDenyRecord, 0)
	err = dao.DefaultStore().DB().Order("id DESC").Limit(limit).Find(&details).Error
	return
}

// CleanupOldDenyRecords removes whitelist deny records older than retention.
func CleanupOldDenyRecords(retention time.Duration) (int64, error) {
	if retention <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-retention)
	res := dao.DefaultStore().DB().Unscoped().Where("created_at < ?", cutoff).Delete(&model.WhiteListDenyRecord{})
	return res.RowsAffected, res.Error
}
