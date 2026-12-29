import { useMemo, useState } from "react";
import { Button, Input, Table, Tooltip } from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  HistoryOutlined,
  ReloadOutlined,
  SearchOutlined,
} from "@ant-design/icons";
import PageHeader from "../../components/PageHeader";
import EmptyState from "../../components/EmptyState";
import ErrorState from "../../components/ErrorState";
import LoadingState from "../../components/LoadingState";
import useApi from "../../hooks/useApi";
import apis from "../../apis/apis";
import { apiGet } from "../../api/client";
import { formatDateTime, formatNumber } from "../../utils/format";
import type { AuditLogItem } from "../../types";

const { Search } = Input;

export default function AuditLogPage() {
  const [query, setQuery] = useState("");
  const { data, error, loading, reload } = useApi<AuditLogItem[]>(
    (signal) => apiGet<AuditLogItem[]>(`${apis.statsAuditListApi}?limit=200`, { signal }),
    { pollMs: 15000 }
  );

  const list = useMemo(() => (Array.isArray(data) ? data : []), [data]);
  const filtered = useMemo(() => {
    if (!query) {
      return list;
    }
    const kw = query.toLowerCase();
    return list.filter((it) =>
      [it.user_name, it.auth_type, it.action, it.target, it.detail, it.client_ip]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(kw)
    );
  }, [list, query]);

  const columns: ColumnsType<AuditLogItem> = [
    {
      title: "时间",
      dataIndex: "CreatedAt",
      key: "CreatedAt",
      width: 170,
      render: (value: string) => (
        <span className="mono-text cell-muted">{formatDateTime(value)}</span>
      ),
    },
    {
      title: "操作者",
      key: "actor",
      width: 150,
      render: (_, record) => (
        <div className="cell-stack">
          <span className="cell-primary">{record.user_name || "-"}</span>
          <span className="cell-muted">{record.auth_type || "-"}</span>
        </div>
      ),
    },
    {
      title: "动作",
      dataIndex: "action",
      key: "action",
      width: 160,
      render: (value: string) => <span className="tag-mono">{value}</span>,
    },
    {
      title: "目标",
      dataIndex: "target",
      key: "target",
      width: 90,
      render: (value: string) => (
        <span className="mono-text">{value || "-"}</span>
      ),
    },
    {
      title: "来源 IP",
      dataIndex: "client_ip",
      key: "client_ip",
      width: 140,
      render: (value: string) => (
        <span className="mono-text">{value || "-"}</span>
      ),
    },
    {
      title: "详情",
      dataIndex: "detail",
      key: "detail",
      render: (value: string) => (
        <Tooltip title={value}>
          <span className="cell-muted">{value || "-"}</span>
        </Tooltip>
      ),
    },
  ];

  return (
    <>
      <PageHeader
        eyebrow="Audit"
        title="操作审计"
        description="控制面所有变更操作（规则增删改、启停、限速、临时白名单、踢连接）均在此留痕。"
        actions={
          <Button icon={<ReloadOutlined />} onClick={reload} loading={loading}>
            刷新
          </Button>
        }
      />

      {error && !data && (
        <div className="panel">
          <ErrorState error={error} onRetry={reload} title="无法读取审计日志" />
        </div>
      )}

      {loading && !data && (
        <div className="panel">
          <div className="panel-body">
            <LoadingState rows={6} />
          </div>
        </div>
      )}

      {data && (
        <section className="panel">
          <div className="panel-header">
            <div>
              <h2 className="panel-title">操作记录</h2>
              <p className="panel-subtitle">
                共 {formatNumber(list.length)} 条记录（默认保留 30 天）
              </p>
            </div>
            <div className="toolbar">
              <Search
                allowClear
                className="search"
                placeholder="搜索用户、动作、目标或 IP"
                prefix={<SearchOutlined />}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                aria-label="搜索审计日志"
              />
            </div>
          </div>
          <div className="panel-body flush">
            {filtered.length === 0 ? (
              <EmptyState
                icon={<HistoryOutlined />}
                title="暂无操作记录"
                description="控制面变更操作会自动记录在这里。"
              />
            ) : (
              <Table<AuditLogItem>
                rowKey="ID"
                columns={columns}
                dataSource={filtered}
                scroll={{ x: 860 }}
                pagination={{
                  pageSize: 20,
                  showSizeChanger: true,
                  pageSizeOptions: ["20", "50", "100"],
                  showTotal: (total) => `共 ${total} 条`,
                }}
              />
            )}
          </div>
        </section>
      )}
    </>
  );
}
