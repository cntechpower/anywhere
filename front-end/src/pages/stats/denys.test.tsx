import { fireEvent, render, screen } from "@testing-library/react";
import { vi } from "vitest";
import WhiteListDenyList from "./denys";

const mockUseApi = vi.fn();
vi.mock("../../hooks/useApi", () => ({
  default: (...args: unknown[]) => mockUseApi(...args),
}));
vi.mock("../../hooks/useMediaQuery", () => ({
  default: () => false,
}));

test("renders whitelist deny records and filters by IP", () => {
  mockUseApi.mockReturnValue({
    data: [
      {
        id: 101,
        ctime: 1700000000,
        ip: "203.0.113.5",
        local_addr: "127.0.0.1:22",
        user_name: "admin",
        zone_name: "asia-shanghai",
      },
      {
        id: 102,
        ctime: 1700000060,
        ip: "198.51.100.9",
        local_addr: "127.0.0.1:80",
        user_name: "admin",
        zone_name: "us-west",
      },
    ],
    error: null,
    loading: false,
    reload: vi.fn(),
  });

  render(<WhiteListDenyList />);

  expect(screen.getByText("203.0.113.5")).toBeInTheDocument();
  expect(screen.getByText("198.51.100.9")).toBeInTheDocument();

  const search = screen.getByLabelText("搜索拦截记录");
  fireEvent.change(search, { target: { value: "203.0.113.5" } });

  expect(screen.getByText("203.0.113.5")).toBeInTheDocument();
  expect(screen.queryByText("198.51.100.9")).not.toBeInTheDocument();
});
