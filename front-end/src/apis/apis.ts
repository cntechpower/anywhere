const prefix = import.meta.env.VITE_API_PREFIX ?? "";

export const apis = {
  proxyConfigListApi: `${prefix}/api/v1/proxy/list`,
  proxyConfigPortCheckApi: `${prefix}/api/v1/proxy/port/check`,
  proxyConfigAddApi: `${prefix}/api/v1/proxy/add`,
  proxyConfigUpdateApi: `${prefix}/api/v1/proxy/update`,
  proxyConfigToggleApi: `${prefix}/api/v1/proxy/toggle`,
  proxyConfigRemarkApi: `${prefix}/api/v1/proxy/remark`,
  proxyConfigP2PApi: `${prefix}/api/v1/proxy/p2p`,
  proxyConfigCompressApi: `${prefix}/api/v1/proxy/compress`,
  proxyConfigRateLimitApi: `${prefix}/api/v1/proxy/ratelimit`,
  proxyConfigListenIPApi: `${prefix}/api/v1/proxy/listenip`,
  proxyConfigProbeApi: `${prefix}/api/v1/proxy/probe`,
  proxyConfigTempWhitelistApi: `${prefix}/api/v1/proxy/whitelist/temp`,
  proxyAgentListApi: `${prefix}/api/v1/agent/list`,
  proxyZoneListApi: `${prefix}/api/v1/zone/list`,
  proxyAgentDelApi: `${prefix}/api/v1/proxy/delete`,
  userLoginApi: `${prefix}/user_login`,
  userLogoutApi: `${prefix}/user_logout`,
  // support api
  getLocalIpAPI: `${prefix}/api/v1/support/ip`,
  getSummaryApi: `${prefix}/api/v1/summary`,
  getWhoAmIApi: `${prefix}/api/v1/whoami`,
  getSystemInfoApi: `${prefix}/api/v1/system/info`,
  // stats api
  statsGetConnectionListApi: `${prefix}/api/v1/connection/list`,
  statsKillConnectionApi: `${prefix}/api/v1/connection/kill`,
  statsWhiteListDenysApi: `${prefix}/api/v1/whitelist/denys`,
  statsAuditListApi: `${prefix}/api/v1/audit/list`,
};

export default apis;
