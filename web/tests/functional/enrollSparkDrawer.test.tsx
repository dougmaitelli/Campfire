import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";
import * as sparks from "../../src/api/sparks";
import { EnrollSparkDrawer } from "../../src/drawers/EnrollSparkDrawer";

const spark: sparks.Spark = {
  id: "node",
  name: "Node",
  description: "",
  disabled: false,
  connected: false,
  game_address: "127.0.0.1",
  cpu_limit: 1,
  memory_mb: 1024,
  disk_mb: 4096,
  port_allocations: [],
  created_at: "2026-10-24T00:00:00Z",
};
const enrollment = {
  token: "oneTimeToken",
  expires_at: "2026-10-24T00:15:00Z",
};

beforeEach(() => {
  HTMLDialogElement.prototype.showModal = function () {
    this.setAttribute("open", "");
  };
  HTMLDialogElement.prototype.close = function () {
    this.removeAttribute("open");
  };
});

test.each(["192.168.1.10", "10.0.2.3", "172.18.0.4", "[fd12::2]"])(
  "HTTP panel on %s selects the HTTPS installation command without a clipboard",
  async (host) => {
    vi.stubGlobal("location", new URL(`http://${host}:8080`));
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: undefined,
    });
    vi.spyOn(sparks, "createSparkEnrollment").mockResolvedValue({
      ...enrollment,
      server_ca:
        "-----BEGIN CERTIFICATE-----\npublicCA\n-----END CERTIFICATE-----\n",
    });
    render(<EnrollSparkDrawer spark={spark} onClose={vi.fn()} />);
    const command = await screen.findByLabelText<HTMLTextAreaElement>(
      "Installation command",
    );
    expect(command.value).toContain(enrollment.token);
    expect(command.value).toContain(`https://${host}:8443/spark/install.sh`);
    expect(command.value).not.toContain("http://");
    expect(screen.queryByLabelText(/Private CA file/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Copy command" }));
    await screen.findByText(/Select and copy the command/);
    expect(document.activeElement).toBe(command);
    expect(command.selectionStart).toBe(0);
    expect(command.selectionEnd).toBe(command.value.length);
  },
);

test.each(["https://192.168.1.10", "http://localhost", "http://[::1]"])(
  "%s uses the dedicated agent URL and can retry a denied copy",
  async (origin) => {
    vi.stubGlobal("location", new URL(origin));
    const writeText = vi
      .fn()
      .mockRejectedValueOnce(new Error("Denied"))
      .mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    vi.spyOn(sparks, "createSparkEnrollment").mockResolvedValue({
      ...enrollment,
      agent_url: "https://spark.test:9443",
    });
    render(<EnrollSparkDrawer spark={spark} onClose={vi.fn()} />);
    const command = await screen.findByLabelText<HTMLTextAreaElement>(
      "Installation command",
    );
    expect(command.value).toContain("https://spark.test:9443/spark/install.sh");
    const file = screen.getByLabelText(/Private CA file/);
    const copy = screen.getByRole<HTMLButtonElement>("button", {
      name: "Copy command",
    });
    fireEvent.change(file, { target: { value: "ca.crt" } });
    expect(copy.disabled).toBe(true);
    expect(command.value).toBe("");
    fireEvent.change(file, { target: { value: "/etc/agent-ca.crt" } });
    expect(command.value).toContain("/etc/agent-ca.crt");
    fireEvent.click(copy);
    await screen.findByText(/Select and copy the command/);
    expect(command.selectionStart).toBe(0);
    expect(command.selectionEnd).toBe(command.value.length);
    fireEvent.click(copy);
    await screen.findByRole("button", { name: "Copied" });
    expect(writeText).toHaveBeenCalledWith(command.value);
    expect(screen.queryByText(/Select and copy the command/)).toBeNull();
  },
);
