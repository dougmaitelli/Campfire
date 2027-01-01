import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { ServerConsole } from "../../src/components/servers/ServerConsole";
import { Permission } from "../../src/contracts/permissions";
import { RuntimeState } from "../../src/contracts/domains";
import { serverFixture } from "../fixtures";

vi.mock("../../src/hooks/useNavigationGuard", () => ({
  useNavigationGuard: vi.fn(),
}));
vi.mock("../../src/components/terminal/LogTerminal", () => ({
  LogTerminal: ({ children }: { children: ReactNode }) => (
    <div>
      Console output
      {children}
    </div>
  ),
}));

test.each([
  [undefined, true, true, true],
  [true, true, true, true],
  [false, true, false, false],
  [undefined, false, false, true],
  [true, false, false, true],
  [false, false, false, false],
])(
  "console capability %s and write permission %s yield input %s and history %s",
  async (enabled, write, visible, history) => {
    const server = serverFixture({
      id: "game",
      permissions: [
        Permission.ServerView,
        Permission.ServerConsoleRead,
        ...(write ? [Permission.ServerConsoleWrite] : []),
      ],
      ...(enabled === undefined ? {} : { console_commands: enabled }),
      status: RuntimeState.Running,
    });
    render(<ServerConsole server={server} />);
    await screen.findByText("Console output");
    expect(screen.queryByRole("combobox", { name: "Command" }) !== null).toBe(
      visible,
    );
    expect(
      screen.queryByRole("button", { name: "Send command" }) !== null,
    ).toBe(visible);
    expect(
      screen.queryByRole("button", { name: "Command history" }) !== null,
    ).toBe(history);
  },
);
