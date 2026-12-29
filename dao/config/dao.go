package config

import (
	"github.com/cntechpower/anywhere/internal/log"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
)

func Save(config *model.ProxyConfig) (err error) {
	err = dao.DefaultStore().DB().Save(config).Error
	return
}

func Remove(id uint) (err error) {
	err = dao.DefaultStore().DB().Delete(&model.ProxyConfig{}, "id = ?", id).Error
	return
}

// RemoveByKey deletes the row matching the natural key of a proxy config.
func RemoveByKey(userName, zoneName string, remotePort int, localAddr string) (err error) {
	err = dao.DefaultStore().DB().Where("user_name = ?", userName).
		Where("zone_name = ?", zoneName).
		Where("remote_port = ?", remotePort).
		Where("local_addr = ?", localAddr).
		Delete(&model.ProxyConfig{}).Error
	return
}

// Update only touches the whitelist columns. It must not use Save with a
// partially filled struct: Save would insert a new row instead of updating.
func Update(config *model.ProxyConfig) (err error) {
	err = dao.DefaultStore().DB().Model(&model.ProxyConfig{}).
		Where("user_name = ?", config.UserName).
		Where("zone_name = ?", config.ZoneName).
		Where("remote_port = ?", config.RemotePort).
		Where("local_addr = ?", config.LocalAddr).
		Updates(map[string]interface{}{
			"is_white_list_on": config.IsWhiteListOn,
			"white_cidr_list":  config.WhiteCidrList,
		}).Error
	return
}

// Get returns the stored proxy config for the natural key.
func Get(userName, zoneName string, remotePort int, localAddr string) (*model.ProxyConfig, error) {
	cfg := &model.ProxyConfig{}
	err := dao.DefaultStore().DB().Where("user_name = ?", userName).
		Where("zone_name = ?", zoneName).
		Where("remote_port = ?", remotePort).
		Where("local_addr = ?", localAddr).
		First(cfg).Error
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func IsExist(userName, zoneName string, remotePort int) (exist bool, err error) {
	count := int64(0)
	err = dao.DefaultStore().DB().Model(&model.ProxyConfig{}).Where("user_name=?", userName).
		Where("zone_name=?", zoneName).
		Where("remote_port=?", remotePort).Count(&count).Error
	if err != nil {
		return
	}
	exist = count >= 1
	return
}

func Migrate() (err error) {
	h := log.NewHeader("MigrateFileToDB")
	cs, err := parseProxyConfigFile()
	if err != nil {
		return
	}
	for _, u := range cs.ProxyConfigs {
		for _, c := range u {
			if err = Save(c); err != nil {
				h.Errorf("save %+v to db error: %+v", c, err)
			}
		}
	}
	return
}

// IteratorByZone streams the proxy configs of a single zone instead of
// scanning the whole table for every zone.
func IteratorByZone(userName, zoneName string, fn func(c *model.ProxyConfig)) (err error) {
	res := make([]*model.ProxyConfig, 0)
	err = dao.DefaultStore().DB().Where("user_name = ?", userName).
		Where("zone_name = ?", zoneName).Find(&res).Error
	if err != nil {
		return err
	}
	for _, c := range res {
		fn(c)
	}
	return nil
}

func Iterator(fn func(c *model.ProxyConfig)) (err error) {
	res := make([]*model.ProxyConfig, 0)
	err = dao.DefaultStore().DB().Find(&res).Error
	if err != nil {
		return err
	}
	for _, c := range res {
		tmpC := c
		fn(tmpC)
	}
	return
}

func GetById(id int64) (res *model.ProxyConfig, err error) {
	res = &model.ProxyConfig{}
	err = dao.DefaultStore().DB().First(res, "id = ?", id).Error
	return
}

// UpdateRemark updates only the remark column for the given proxy config ID.
func UpdateRemark(id uint, remark string) error {
	return dao.DefaultStore().DB().Model(&model.ProxyConfig{}).Where("id = ?", id).Update("remark", remark).Error
}

// UpdateEnabled updates only the enabled column for the given proxy config ID.
func UpdateEnabled(id uint, enabled bool) error {
	return dao.DefaultStore().DB().Model(&model.ProxyConfig{}).Where("id = ?", id).Update("enabled", enabled).Error
}

// UpdatePreferP2P updates only the prefer_p2p column for the given proxy config ID.
func UpdatePreferP2P(id uint, preferP2P bool) error {
	return dao.DefaultStore().DB().Model(&model.ProxyConfig{}).Where("id = ?", id).Update("prefer_p2p", preferP2P).Error
}

// UpdateCompress updates only the compress column for the given proxy config ID.
func UpdateCompress(id uint, compress bool) error {
	return dao.DefaultStore().DB().Model(&model.ProxyConfig{}).Where("id = ?", id).Update("compress", compress).Error
}

// UpdateBandwidthLimitKBps updates only the bandwidth_limit_kbps column for the given proxy config ID.
func UpdateBandwidthLimitKBps(id uint, kbps int) error {
	if kbps < 0 {
		kbps = 0
	}
	return dao.DefaultStore().DB().Model(&model.ProxyConfig{}).Where("id = ?", id).Update("bandwidth_limit_kbps", kbps).Error
}

// UpdateListenIP updates only the listen_ip column for the given proxy config ID.
func UpdateListenIP(id uint, listenIP string) error {
	return dao.DefaultStore().DB().Model(&model.ProxyConfig{}).Where("id = ?", id).Update("listen_ip", listenIP).Error
}
