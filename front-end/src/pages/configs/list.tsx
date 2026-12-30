import { useEffect, useMemo, useRef, useState } from "react";
import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Segmented,
  Switch,
  Table,
  Tooltip,
  message,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  CopyOutlined,
  DeleteOutlined,
  DownloadOutlined,
  EditOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  ThunderboltOutlined,
  UploadOutlined,
} from "@ant-design/icons";
import { Link, useSearchParams } from "react-router-dom";
import PageHeader from "../../components/PageHeader";
import StatusBadge from "../../components/StatusBadge";
import EmptyState from "../../components/EmptyState";
import ErrorState from "../../components/ErrorState";
import LoadingState from "../../components/LoadingState";
import WhiteListFields from "../../components/WhiteListFields";
import useApi from "../../hooks/useApi";
import useMediaQuery from "../../hooks/useMediaQuery";
import apis from "../../apis/apis";
import { apiGet, apiPostForm } from "../../api/client";
import {
  apiErrorMessage,
  formatBytes,
  formatNumber,
} from "../../utils/format";
import type { ProxyConfig, WhiteListValues } from "../../types";

const { Search } = Input;

function matches(record: ProxyConfig, query: string): boolean {
  if (!query) {
    return true;
  }
  const haystack = [
    record.user_name,
    record.zone_name,
    record.local_addr,
    record.remote_port,
    record.whitelist_ips,
    record.listen_type,
    record.remark,
    record.id,
  ]
    .filter((value) => value !== undefined && value !== null)
    .join(" ")
    .toLowerCase();
  return haystack.includes(query.toLowerCase());
}

function listenType(record: ProxyConfig): "TCP" | "UDP" {
  return (record.listen_type ?? "tcp").toLowerCase() === "udp" ? "UDP" : "TCP";
}

function whitelistOn(record: ProxyConfig): boolean {
  return Boolean(record.is_whitelist_on);
}

function isRuleEnabled(record: ProxyConfig): boolean {
  return record.enabled !== false;
}

function isPreferP2P(record: ProxyConfig): boolean {
  return record.prefer_p2p === true;
}

function isCompressed(record: ProxyConfig): boolean {
  return record.compress === true;
}

export default function ProxyConfigList() {
  const [searchParams] = useSearchParams();
  const [query, setQuery] = useState(searchParams.get("q") ?? "");
  const [filterMode, setFilterMode] = useState<string>("all");
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [editing, setEditing] = useState<ProxyConfig | null>(null);
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<WhiteListValues>();
  const isMobile = useMediaQuery("(max-width: 860px)");

  const { data, error, loading, reload } = useApi<ProxyConfig[]>(
    (signal) => apiGet<ProxyConfig[]>(apis.proxyConfigListApi, { signal }),
    { pollMs: 15000 }
  );

  // Keep the array identity stable so downstream useMemo hooks are not
  // invalidated on every render.
  const list = useMemo(() => (Array.isArray(data) ? data : []), [data]);
  const filtered = useMemo(
    () =>
      list
        .filter((record) => {
          if (!matches(record, query)) {
            return false;
          }
          switch (filterMode) {
            case "tcp":
              return listenType(record) === "TCP";
            case "udp":
              return listenType(record) === "UDP";
            case "paused":
              return !isRuleEnabled(record);
            case "p2p":
              return isPreferP2P(record);
            case "compress":
              return isCompressed(record);
            default:
              return true;
          }
        })
        .sort((a, b) => Number(a.remote_port) - Number(b.remote_port)),
    [list, query, filterMode]
  );

  const handleExportJSON = () => {
    const exported = list.map((p) => ({
      user_name: p.user_name ?? "",
      zone_name: p.zone_name ?? "",
      remote_port: p.remote_port,
      local_addr: p.local_addr ?? "",
      listen_type: (p.listen_type ?? "tcp").toLowerCase(),
      listen_ip: p.listen_ip ?? "",
      is_whitelist_on: Boolean(p.is_whitelist_on),
      whitelist_ips: p.whitelist_ips ?? "",
      remark: p.remark ?? "",
      prefer_p2p: Boolean(p.prefer_p2p),
      compress: Boolean(p.compress),
      bandwidth_limit_kbps: p.bandwidth_limit_kbps ?? 0,
    }));
    const blob = new Blob([JSON.stringify(exported, null, 2) + "\n"], {
      type: "application/json",
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "anywhere-proxies.json";
    a.click();
    URL.revokeObjectURL(url);
    message.success(`已导出 ${exported.length} 条规则`);
  };

  const handleImportFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) {
      return;
    }
    try {
      const text = await file.text();
      const rules = JSON.parse(text) as Array<Record<string, unknown>>;
      if (!Array.isArray(rules)) {
        message.error("JSON 格式错误：需要规则数组");
        return;
      }
      const existingKeys = new Set(
        list.map((p) => `${p.user_name}/${p.zone_name}:${p.remote_port}->${p.local_addr}`)
      );
      let created = 0;
      let skipped = 0;
      for (const r of rules) {
        const key = `${r.user_name}/${r.zone_name}:${r.remote_port}->${r.local_addr}`;
        if (existingKeys.has(key)) {
          skipped++;
          continue;
        }
        await apiPostForm(apis.proxyConfigAddApi, {
          user_name: String(r.user_name ?? ""),
          zone_name: String(r.zone_name ?? ""),
          remote_port: Number(r.remote_port ?? 0),
          local_addr: String(r.local_addr ?? ""),
          listen_type: String(r.listen_type ?? "tcp"),
          listen_ip: String(r.listen_ip ?? ""),
          white_list_enable: Boolean(r.is_whitelist_on),
          white_list_ips: String(r.whitelist_ips ?? ""),
          remark: String(r.remark ?? ""),
          prefer_p2p: Boolean(r.prefer_p2p),
          compress: Boolean(r.compress),
          bandwidth_limit_kbps: Number(r.bandwidth_limit_kbps ?? 0),
        });
        existingKeys.add(key);
        created++;
      }
      message.success(`导入完成：新增 ${created} 条，跳过 ${skipped} 条已存在规则`);
      reload();
    } catch (err) {
      message.error(apiErrorMessage(err));
    }
  };

  const whitelistCount = list.filter(whitelistOn).length;
  const udpCount = list.filter((record) => listenType(record) === "UDP").length;

  useEffect(() => {
    if (editing) {
      form.setFieldsValue({
        white_list_enable: whitelistOn(editing),
        white_list_ips: editing.whitelist_ips ?? "",
        remark: editing.remark ?? "",
      });
    }
  }, [editing, form]);

  const handleDelete = async (record: ProxyConfig) => {
    try {
      await apiPostForm(apis.proxyAgentDelApi, { id: record.id });
      message.success("配置已删除");
      reload();
    } catch (err) {
      message.error(apiErrorMessage(err));
    }
  };

  const handleToggle = async (record: ProxyConfig, next: boolean) => {
    try {
      await apiPostForm(apis.proxyConfigToggleApi, {
        id: record.id,
        enabled: next,
      });
      message.success(next ? "配置已启用" : "配置已暂停");
      reload();
    } catch (err) {
      message.error(apiErrorMessage(err));
    }
  };

  const handleToggleP2P = async (record: ProxyConfig, next: boolean) => {
    try {
      await apiPostForm(apis.proxyConfigP2PApi, {
        id: record.id,
        prefer_p2p: next,
      });
      message.success(next ? "已开启 P2P 打洞优先" : "已关闭 P2P 打洞优先");
      reload();
    } catch (err) {
      message.error(apiErrorMessage(err));
    }
  };

  const handleToggleCompress = async (record: ProxyConfig, next: boolean) => {
    try {
      await apiPostForm(apis.proxyConfigCompressApi, {
        id: record.id,
        compress: next,
      });
      message.success(next ? "已开启 Snappy 压缩" : "已关闭 Snappy 压缩");
      reload();
    } catch (err) {
      message.error(apiErrorMessage(err));
    }
  };

  const handleUpdate = async (values: WhiteListValues) => {
    if (!editing) {
      return;
    }
    setSaving(true);
    try {
      await apiPostForm(apis.proxyConfigUpdateApi, {
        user_name: editing.user_name,
        zone_name: editing.zone_name,
        local_addr: editing.local_addr,
        remote_port: editing.remote_port,
        white_list_enable: Boolean(values.white_list_enable),
        white_list_ips: values.white_list_ips ?? "",
      });
      const nextRemark = (values.remark ?? "").trim();
      if (nextRemark !== (editing.remark ?? "")) {
        await apiPostForm(apis.proxyConfigRemarkApi, {
          id: editing.id,
          remark: nextRemark,
        });
      }
      const nextLimit = Number(values.bandwidth_limit_kbps ?? 0);
      if (nextLimit !== Number(editing.bandwidth_limit_kbps ?? 0)) {
        await apiPostForm(apis.proxyConfigRateLimitApi, {
          id: editing.id,
          bandwidth_limit_kbps: nextLimit,
        });
      }
      const nextListenIP = (values.listen_ip ?? "").trim();
      if (nextListenIP !== (editing.listen_ip ?? "")) {
        await apiPostForm(apis.proxyConfigListenIPApi, {
          id: editing.id,
          listen_ip: nextListenIP,
        });
      }
      message.success("配置已更新");
      setEditing(null);
      reload();
    } catch (err) {
      message.error(apiErrorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  const handleCopyCommand = async (record: ProxyConfig) => {
    const host = window.location.hostname || "<server>";
    let cmd = `${host}:${record.remote_port}`;
    if (isPreferP2P(record)) {
      cmd = `anywherectl connect --port ${record.remote_port} --listen 127.0.0.1:${record.remote_port}`;
    } else if (record.listen_ip === "127.0.0.1") {
      cmd = `ssh -N -L ${record.remote_port}:127.0.0.1:${record.remote_port} root@${host}`;
    }
    try {
      await navigator.clipboard.writeText(cmd);
      message.success(`已复制：${cmd}`);
    } catch {
      message.info(cmd);
    }
  };

  const handleProbe = async (record: ProxyConfig) => {
    try {
      const res = await apiPostForm<{
        reachable: boolean;
        latency_ms: number;
        agent_id?: string;
        error?: string;
      }>(apis.proxyConfigProbeApi, { id: record.id });
      if (res.reachable) {
        message.success(
          `目标可达（${res.latency_ms} ms，经由 ${res.agent_id || "agent"}）`
        );
      } else {
        message.error(`目标不可达：${res.error || "连接失败"}`);
      }
    } catch (err) {
      message.error(apiErrorMessage(err));
    }
  };

  const columns: ColumnsType<ProxyConfig> = [
    {
      title: "公网入口",
      key: "entry",
      width: 170,
      sorter: (a, b) => Number(a.remote_port) - Number(b.remote_port),
      render: (_, record) => (
        <div className="cell-stack">
          <span className="tag-mono">{listenType(record)}</span>
          <span className="mono-text">
            {record.listen_ip ? `${record.listen_ip}:` : ":"}
            {record.remote_port}
          </span>
          {Boolean(record.bandwidth_limit_kbps && record.bandwidth_limit_kbps > 0) && (
            <span className="cell-muted" style={{ fontSize: 11 }}>
              限速 {record.bandwidth_limit_kbps} KiB/s
            </span>
          )}
        </div>
      ),
    },
    {
      title: "内网目标",
      dataIndex: "local_addr",
      key: "local_addr",
      render: (value: string | undefined, record: ProxyConfig) => (
        <div className="cell-stack">
          <span className="mono-text">{value || "-"}</span>
          {record.remark && (
            <span className="cell-muted" style={{ fontSize: 12 }}>
              {record.remark}
            </span>
          )}
        </div>
      ),
    },
    {
      title: "状态",
      key: "enabled",
      width: 100,
      render: (_, record) => (
        <Switch
          size="small"
          checked={isRuleEnabled(record)}
          checkedChildren="启用"
          unCheckedChildren="暂停"
          onChange={(checked) => handleToggle(record, checked)}
        />
      ),
    },
    {
      title: (
        <Tooltip title="开启后优先尝试 UDP P2P 打洞直连，失败自动回退中转（默认关闭）">
          <span>P2P 优先</span>
        </Tooltip>
      ),
      key: "prefer_p2p",
      width: 100,
      render: (_, record) => (
        <Switch
          size="small"
          checked={isPreferP2P(record)}
          checkedChildren="优先"
          unCheckedChildren="中转"
          onChange={(checked) => handleToggleP2P(record, checked)}
        />
      ),
    },
    {
      title: (
        <Tooltip title="开启后对 TCP yamux 流启用 Snappy 压缩，弱网/VNC/文本场景更省带宽（默认关闭）">
          <span>压缩</span>
        </Tooltip>
      ),
      key: "compress",
      width: 90,
      render: (_, record) => (
        <Switch
          size="small"
          checked={isCompressed(record)}
          checkedChildren="开"
          unCheckedChildren="关"
          onChange={(checked) => handleToggleCompress(record, checked)}
        />
      ),
    },
    {
      title: "归属",
      key: "owner",
      render: (_, record) => (
        <div className="cell-stack">
          <span className="cell-primary">{record.user_name || "-"}</span>
          <span className="cell-muted">{record.zone_name || "-"}</span>
        </div>
      ),
    },
    {
      title: "流量（进 / 出）",
      key: "flow",
      width: 190,
      render: (_, record) => (
        <span className="mono-text">
          {formatBytes(record.network_flow_remote_to_local_in_bytes)} /{" "}
          {formatBytes(record.network_flow_local_to_remote_in_bytes)}
        </span>
      ),
    },
    {
      title: "连接 / 拒绝",
      key: "connects",
      width: 130,
      render: (_, record) => (
        <span className="mono-text">
          {formatNumber(record.proxy_connect_count)} /{" "}
          <span
            style={{
              color:
                Number(record.proxy_connect_reject_count) > 0
                  ? "var(--danger)"
                  : "inherit",
            }}
          >
            {formatNumber(record.proxy_connect_reject_count)}
          </span>
        </span>
      ),
    },
    {
      title: "白名单",
      key: "whitelist",
      width: 130,
      render: (_, record) =>
        whitelistOn(record) ? (
          <Tooltip title={record.whitelist_ips || "未配置 CIDR"}>
            <StatusBadge tone="ok">已开启</StatusBadge>
          </Tooltip>
        ) : (
          <StatusBadge>未开启</StatusBadge>
        ),
    },
    {
      title: "操作",
      key: "actions",
      width: 170,
      align: "right",
      render: (_, record) => (
        <div className="inline-actions" style={{ justifyContent: "flex-end" }}>
          <Tooltip title="复制连接命令">
            <Button
              type="text"
              size="small"
              icon={<CopyOutlined />}
              aria-label={`复制端口 ${record.remote_port} 的连接命令`}
              onClick={() => handleCopyCommand(record)}
            />
          </Tooltip>
          <Tooltip title="拨测内网目标">
            <Button
              type="text"
              size="small"
              icon={<ThunderboltOutlined />}
              aria-label={`拨测端口 ${record.remote_port} 的内网目标`}
              onClick={() => handleProbe(record)}
            />
          </Tooltip>
          <Tooltip title="编辑配置">
            <Button
              type="text"
              size="small"
              icon={<EditOutlined />}
              aria-label={`编辑端口 ${record.remote_port} 的白名单`}
              onClick={() => setEditing(record)}
            />
          </Tooltip>
          <Popconfirm
            title={
              <span>
                删除该配置？
                <br />
                <span className="cell-muted">
                  0.0.0.0:{record.remote_port} → {record.local_addr}
                </span>
              </span>
            }
            okText="删除"
            cancelText="取消"
            okButtonProps={{ danger: true }}
            onConfirm={() => handleDelete(record)}
          >
            <Button
              type="text"
              size="small"
              danger
              icon={<DeleteOutlined />}
              aria-label={`删除端口 ${record.remote_port} 的配置`}
            />
          </Popconfirm>
        </div>
      ),
    },
  ];

  const renderMobileCards = () => (
    <div className="stack">
      {filtered.map((record) => (
        <article className="config-card" key={record.id}>
          <div className="row-between">
            <div className="cell-stack">
              <span className="tag-mono">{listenType(record)}</span>
              <span className="mono-text" style={{ fontSize: 16 }}>
                {record.listen_ip ? `${record.listen_ip}:` : ":"}
                {record.remote_port}
              </span>
              {Boolean(record.bandwidth_limit_kbps && record.bandwidth_limit_kbps > 0) && (
                <span className="cell-muted" style={{ fontSize: 11 }}>
                  限速 {record.bandwidth_limit_kbps} KiB/s
                </span>
              )}
            </div>
            <div className="inline-actions">
              <Button
                size="small"
                icon={<CopyOutlined />}
                onClick={() => handleCopyCommand(record)}
                aria-label="复制连接命令"
              />
              <Button
                size="small"
                icon={<ThunderboltOutlined />}
                onClick={() => handleProbe(record)}
                aria-label="拨测内网目标"
              />
              <Button
                size="small"
                icon={<EditOutlined />}
                onClick={() => setEditing(record)}
                aria-label="编辑配置"
              />
              <Popconfirm
                title="删除该配置？"
                okText="删除"
                cancelText="取消"
                okButtonProps={{ danger: true }}
                onConfirm={() => handleDelete(record)}
              >
                <Button
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  aria-label="删除配置"
                />
              </Popconfirm>
            </div>
          </div>
          <div className="divider" />
          <dl className="detail-list">
            <div className="detail-row">
              <dt>内网目标</dt>
              <dd>{record.local_addr || "-"}</dd>
            </div>
            <div className="detail-row">
              <dt>归属</dt>
              <dd>
                {record.user_name} / {record.zone_name}
              </dd>
            </div>
            <div className="detail-row">
              <dt>流量（进 / 出）</dt>
              <dd>
                {formatBytes(record.network_flow_remote_to_local_in_bytes)} /{" "}
                {formatBytes(record.network_flow_local_to_remote_in_bytes)}
              </dd>
            </div>
            <div className="detail-row">
              <dt>连接 / 拒绝</dt>
              <dd>
                {formatNumber(record.proxy_connect_count)} /{" "}
                {formatNumber(record.proxy_connect_reject_count)}
              </dd>
            </div>
            <div className="detail-row">
              <dt>白名单</dt>
              <dd>{whitelistOn(record) ? "已开启" : "未开启"}</dd>
            </div>
          </dl>
        </article>
      ))}
    </div>
  );

  return (
    <>
      <PageHeader
        eyebrow="Proxy configs"
        title="代理配置"
        description="对外端口到内网目标的映射。修改白名单后立即生效，无需重启 Agent。"
        actions={
          <>
            <input
              ref={fileInputRef}
              type="file"
              accept="application/json"
              style={{ display: "none" }}
              onChange={handleImportFile}
            />
            <Button icon={<DownloadOutlined />} onClick={handleExportJSON} disabled={list.length === 0}>
              导出
            </Button>
            <Button icon={<UploadOutlined />} onClick={() => fileInputRef.current?.click()}>
              导入
            </Button>
            <Button icon={<ReloadOutlined />} onClick={reload} loading={loading}>
              刷新
            </Button>
            <Link to="/configs/add">
              <Button type="primary" icon={<PlusOutlined />}>
                新增配置
              </Button>
            </Link>
          </>
        }
      />

      {error && data && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          message="刷新失败，正在显示上一次成功加载的数据"
          description={apiErrorMessage(error)}
        />
      )}

      {!data && loading && (
        <div className="panel">
          <div className="panel-body">
            <LoadingState rows={6} />
          </div>
        </div>
      )}

      {!data && error && (
        <div className="panel">
          <ErrorState error={error} onRetry={reload} title="无法读取配置列表" />
        </div>
      )}

      {data && (
        <section className="panel">
          <div className="panel-header">
            <div>
              <h2 className="panel-title">配置列表</h2>
              <p className="panel-subtitle">
                共 {formatNumber(list.length)} 条 ·{" "}
                {formatNumber(udpCount)} 条 UDP ·{" "}
                {formatNumber(whitelistCount)} 条启用白名单
              </p>
            </div>
            <div className="toolbar" style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
              <Segmented
                size="small"
                value={filterMode}
                onChange={(val) => setFilterMode(String(val))}
                options={[
                  { label: "全部", value: "all" },
                  { label: "TCP", value: "tcp" },
                  { label: "UDP", value: "udp" },
                  { label: "已暂停", value: "paused" },
                  { label: "P2P", value: "p2p" },
                  { label: "压缩", value: "compress" },
                ]}
              />
              <Search
                allowClear
                className="search"
                placeholder="搜索端口、地址、用户或可用区"
                prefix={<SearchOutlined />}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                aria-label="搜索代理配置"
              />
            </div>
          </div>

          <div className="panel-body flush">
            {filtered.length === 0 ? (
              <EmptyState
                icon={<SearchOutlined />}
                title={list.length === 0 ? "还没有代理配置" : "没有匹配的配置"}
                description={
                  list.length === 0
                    ? "创建第一条配置，把公网端口映射到内网服务。"
                    : "尝试调整搜索关键词。"
                }
                action={
                  list.length === 0 ? (
                    <Link to="/configs/add">
                      <Button type="primary" icon={<PlusOutlined />}>
                        新建配置
                      </Button>
                    </Link>
                  ) : null
                }
              />
            ) : isMobile ? (
              <div className="panel-body">{renderMobileCards()}</div>
            ) : (
              <Table<ProxyConfig>
                rowKey="id"
                columns={columns}
                dataSource={filtered}
                scroll={{ x: 980 }}
                pagination={{
                  pageSize: 10,
                  showSizeChanger: true,
                  pageSizeOptions: ["10", "20", "50"],
                  showTotal: (total) => `共 ${total} 条`,
                }}
              />
            )}
          </div>
        </section>
      )}

      <Modal
        title="编辑配置"
        open={Boolean(editing)}
        onCancel={() => setEditing(null)}
        onOk={() => form.submit()}
        okText="保存"
        cancelText="取消"
        confirmLoading={saving}
        destroyOnClose
      >
        {editing && (
          <>
            <p className="cell-muted" style={{ marginTop: 0 }}>
              {listenType(editing)} · 0.0.0.0:{editing.remote_port} →{" "}
              {editing.local_addr}
            </p>
            <Form<WhiteListValues>
              form={form}
              layout="vertical"
              onFinish={handleUpdate}
              initialValues={{
                white_list_enable: whitelistOn(editing),
                white_list_ips: editing.whitelist_ips ?? "",
                listen_ip: editing.listen_ip ?? "",
                remark: editing.remark ?? "",
                bandwidth_limit_kbps: editing.bandwidth_limit_kbps ?? 0,
              }}
            >
              <Form.Item label="备注" name="remark">
                <Input maxLength={120} placeholder="可选备注，如 host:app.example.com" />
              </Form.Item>
              <Form.Item
                label="监听 IP（可选）"
                name="listen_ip"
                extra="留空默认 0.0.0.0；SSH 专用隧道可填 127.0.0.1，保存后热重绑。"
              >
                <Input placeholder="0.0.0.0 或 127.0.0.1" />
              </Form.Item>
              <Form.Item
                label="限速（KiB/s）"
                name="bandwidth_limit_kbps"
                extra="0 表示不限速；仅作用于 TCP 隧道。"
              >
                <InputNumber min={0} style={{ width: "100%" }} placeholder="0" />
              </Form.Item>
              <Form.Item
                label="白名单开关"
                name="white_list_enable"
                valuePropName="checked"
              >
                <Switch checkedChildren="开" unCheckedChildren="关" />
              </Form.Item>
              <Form.Item noStyle shouldUpdate>
                {({ getFieldValue }) => (
                  <WhiteListFields
                    form={form}
                    enabled={Boolean(getFieldValue("white_list_enable"))}
                  />
                )}
              </Form.Item>
            </Form>
          </>
        )}
      </Modal>
    </>
  );
}
