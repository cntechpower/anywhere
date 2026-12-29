import React from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { ConfigProvider, theme } from "antd";
import zhCN from "antd/locale/zh_CN";
import "./index.css";
import "./theme.css";
import "./antd-dark.css";
import App from "./App";
import Home from "./pages/home";
import ProxyConfigList from "./pages/configs/list";
import ProxyConfigAdd from "./pages/configs/add";
import StatsConnsList from "./pages/stats/connection";
import StatsAgentsList from "./pages/stats/agent";
import StatsDenysList from "./pages/stats/denys";
import StatsAuditList from "./pages/stats/audit";
import UserLogin from "./pages/user/login";
import NotFound from "./pages/NotFound";

const rootEl = document.getElementById("root");
if (rootEl) {
  createRoot(rootEl).render(
    <React.StrictMode>
      <ConfigProvider
        locale={zhCN}
        theme={{
          algorithm: theme.darkAlgorithm,
          token: {
            colorPrimary: "#22c55e",
            colorBgContainer: "#151922",
            colorBgElevated: "#1b202c",
            borderRadius: 8,
          },
        }}
      >
        <BrowserRouter>
          <Routes>
            <Route path="/user/login" element={<UserLogin />} />
            <Route
              path="/*"
              element={
                <App>
                  <Routes>
                    <Route path="/" element={<Navigate to="/home" replace />} />
                    <Route path="/home" element={<Home />} />
                    <Route path="/configs/add" element={<ProxyConfigAdd />} />
                    <Route path="/configs/list" element={<ProxyConfigList />} />
                    <Route path="/stats/conns" element={<StatsConnsList />} />
                    <Route path="/stats/agents" element={<StatsAgentsList />} />
                    <Route path="/stats/denys" element={<StatsDenysList />} />
                    <Route path="/stats/audit" element={<StatsAuditList />} />
                    <Route path="*" element={<NotFound />} />
                  </Routes>
                </App>
              }
            />
          </Routes>
        </BrowserRouter>
      </ConfigProvider>
    </React.StrictMode>
  );
}
