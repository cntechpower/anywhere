import { useMemo, useState } from "react";
import { Button, Input, Table } from "antd";
import type { ColumnsType } from "antd/es/table";
import {
  ClockCircleOutlined,
  ReloadOutlined,
  SafetyOutlined,
  SearchOutlined,
} from "@ant-design/icons";
import PageHeader from "../../components/PageHeader";
import StatCard from "../../components/StatCard";
import EmptyState from "../../components/EmptyState";
import ErrorState from "../../components/ErrorState";
import LoadingState from "../../components/LoadingState";
import useApi from "../../hooks/useApi";
import useMediaQuery from "../../hooks/useMediaQuery";
import apis from "../../apis/apis";
import { apiGet } from "../../api/client";
import { formatNumber } from "../../utils/format";
import type { WhiteListDenyRecordItem } from "../../types";

const { Search } = Input;

function formatTimestamp(ctime: number): string {
  if (!ctime) {
    return "-";
  }
  return new Date(ctime * 1000).toLocaleString();
}

function includes(record: WhiteListDenyRecordItem, keyword: string): boolean {
  if (!keyword) {
    return true;
  }
  return [
    record.id,
    record.ip,
    record.zone_name,
    record.user_name,
    record.local_addr,
  ]
    .filter(Boolean)
    .join(" ")
    .toLowerCase()
    .includes(keyword.toLowerCase());
}

export default function WhiteListDenyList() {
  const [query, setQuery] = useState("");
  const isMobile = useMediaQuery("(max-width: 860px)");
  const { data, error, loading, reload } = useApi<WhiteListDenyRecordItem[]>(
    (signal) => apiGet<WhiteListDenyRecordItem[]>(apis.statsWhiteListDenysApi, { signal }),
    { pollMs: 15000 }
  );

  const list = useMemo(() => (Array.isArray(data) ? data : []), [data]);
  const filtered = useMemo(
    () => list.filter((record) => includes(record, query)),
    [list, query]
  );

  const uniqueIPs = new Set(list.map((record) => record.ip));
  const latestTime = list.length > 0 ? formatTimestamp(list[0].ctime) : "-";

  const columns: ColumnsType<WhiteListDenyRecordItem> = [
    {
      title: "ID",
      dataIndex: "id",
      key: "id",
      width: 80,
      render: (value: number) => <span className="mono-text">#{value}</span>,
    },
    {
      title: "来源 IP",
      dataIndex: "ip",
      key: "ip",
      render: (value: string) => (
        <span className="mono-text cell-primary">{value || "-"}</span>
      ),
    },
    {
      title: "可用区",
      dataIndex: "zone_name",
      key: "zone_name",
      render: (value: string) => <span>{value || "-"}</span>,
    },
    {
      title: "内网目标",
      dataIndex: "local_addr",
      key: "local_addr",
      render: (value: string) => <span className="mono-text">{value || "-"}</span>,
    },
    {
      title: "所属用户",
      dataIndex: "user_name",
      key: "user_name",
      render: (value: string) => <span>{value || "-"}</span>,
    },
    {
      title: "拦截时间",
      dataIndex: "ctime",
      key: "ctime",
      render: (value: number) => (
        <span className="mono-text">{formatTimestamp(value)}</span>
      ),
    },
  ];

  const renderMobileCards = () => (
    <div className="stack">
      {filtered.map((record) => (
        <article className="conn-card" key={record.id}>
          <div className="row-between">
            <span className="mono-text cell-primary">{record.ip}</span>
            <span className="cell-muted">#{record.id}</span>
          </div>
          <div className="divider" />
          <dl className="detail-list">
            <div className="detail-row">
              <dt>可用区</dt>
              <dd>{record.zone_name || "-"}</dd>
            </div>
            <div className="detail-row">
              <dt>内网目标</dt>
              <dd>{record.local_addr || "-"}</dd>
            </div>
            <div className="detail-row">
              <dt>所属用户</dt>
              <dd>{record.user_name || "-"}</dd>
            </div>
            <div className="detail-row">
              <dt>拦截时间</dt>
              <dd>{formatTimestamp(record.ctime)}</dd>
            </div>
          </dl>
        </article>
      ))}
    </div>
  );

  return (
    <>
      <PageHeader
        eyebrow="Security audit"
        title="拦截"
        description="白名单拦截审计记录，保留最近 7 天，每 15 秒自动刷新。"
        actions={
          <Button icon={<ReloadOutlined />} onClick={reload} loading={loading}>
            刷新
          </Button>
        }
      />

      {!data && loading && <LoadingState variant="cards" />}
      {!data && error && (
        <div className="panel">
          <ErrorState error={error} onRetry={reload} title="无法读取拦截记录" />
        </div>
      )}

      {data && (
        <>
          <div className="grid stats-grid" style={{ marginBottom: 20 }}>
            <StatCard
              label="拦截记录"
              value={formatNumber(list.length)}
              hint="最近审计窗口"
              icon={<SafetyOutlined />}
            />
            <StatCard
              label="独立来源 IP"
              value={formatNumber(uniqueIPs.size)}
              hint="去重后的触发地址"
              icon={<SafetyOutlined />}
              tone="info"
            />
            <StatCard
              label="最近拦截"
              value={latestTime}
              hint="最新一条拦截时间"
              icon={<ClockCircleOutlined />}
            />
          </div>

          <section className="panel">
            <div className="panel-header">
              <div>
                <h2 className="panel-title">白名单拦截列表</h2>
                <p className="panel-subtitle">
                  共 {formatNumber(list.length)} 条记录
                </p>
              </div>
              <Search
                allowClear
                className="search"
                placeholder="搜索来源 IP、可用区或目标地址"
                prefix={<SearchOutlined />}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                aria-label="搜索拦截记录"
              />
            </div>
            <div className="panel-body flush">
              {filtered.length === 0 ? (
                <EmptyState
                  icon={<SafetyOutlined />}
                  title={
                    list.length === 0 ? "暂无白名单拦截记录" : "没有匹配的记录"
                  }
                  description={
                    list.length === 0
                      ? "当开启白名单的端口拦截到未授权 IP 时，记录会显示在这里。"
                      : "尝试调整搜索关键词。"
                  }
                />
              ) : isMobile ? (
                <div className="panel-body">{renderMobileCards()}</div>
              ) : (
                <Table<WhiteListDenyRecordItem>
                  rowKey="id"
                  columns={columns}
                  dataSource={filtered}
                  pagination={{ pageSize: 20, hideOnSinglePage: true }}
                  scroll={{ x: 860 }}
                />
              )}
            </div>
          </section>
        </>
      )}
    </>
  );
}
