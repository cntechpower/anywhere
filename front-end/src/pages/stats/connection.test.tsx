import { render, screen } from "@testing-library/react";
import { vi } from "vitest";
import ConnectionList from "./connection";

const mockUseApi = vi.fn();
vi.mock("../../hooks/useApi", () => ({
  default: (...args: unknown[]) => mockUseApi(...args),
}));
vi.mock("../../hooks/useMediaQuery", () => ({
  default: () => false,
}));

test("renders TCP and UDP protocol tags for active sessions", () => {
  mockUseApi
    .mockReturnValueOnce({
      data: [
        {
          id: 1,
          src_remote_addr: "10.0.0.5:50001",
          src_local_addr: "0.0.0.0:18080",
          src_name: "127.0.0.1:80",
          dst_name: "agent-1",
          dst_local_addr: "127.0.0.1:80",
        },
        {
          id: 2,
          src_remote_addr: "10.0.0.6:55555",
          src_local_addr: "0.0.0.0:15353",
          src_name: "udp-client",
          dst_name: "127.0.0.1:5353",
          dst_local_addr: "127.0.0.1:5353",
        },
      ],
      error: null,
      loading: false,
      reload: vi.fn(),
    })
    .mockReturnValueOnce({
      data: [],
      error: null,
      loading: false,
      reload: vi.fn(),
    });

  render(<ConnectionList />);

  expect(screen.getByText("TCP")).toBeInTheDocument();
  expect(screen.getByText("UDP")).toBeInTheDocument();
  expect(screen.getByLabelText("断开连接 1")).toBeEnabled();
});
