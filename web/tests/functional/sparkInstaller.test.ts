import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtemp, writeFile, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { test } from "vitest";
import {
  sparkInstallCommand,
  validAgentAddress,
} from "../../src/components/sparks/installCommand";

const installer = resolve(
  import.meta.dirname,
  "../../../backend/internal/campfire/sparkbundle/install-spark.sh",
);
const panel = "https://agents.test:8443";
const certificate =
  "-----BEGIN CERTIFICATE-----\npublicCA\n-----END CERTIFICATE-----\n";

function preflight(address: string, ...args: string[]) {
  return spawnSync(
    "/bin/bash",
    [installer, "--panel", address, "--token", "testtoken", ...args],
    { env: { PATH: "" }, encoding: "utf8" },
  );
}

test("installer lists every missing dependency before changing the host", () => {
  const result = preflight("https://[fd00::1]:8443/");
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Missing required dependencies:/);
  for (const name of [
    "curl",
    "tar",
    "sha256sum",
    "install",
    "systemctl",
    "systemd-run",
    "sed",
    "docker",
    "uname",
    "mktemp",
    "chmod",
    "rm",
    "grep",
  ]) {
    assert.ok(
      result.stderr.includes(`  - ${name}\n`),
      `missing ${name} from report`,
    );
  }
});

test.each(["system", "private", "generated"])(
  "bootstrap verifies the installer and passes the same %s trust to Spark",
  async (trust) => {
    const directory = await mkdtemp(join(tmpdir(), "spark-installer-test-"));
    try {
      const caFile =
        trust === "private"
          ? join(directory, "CA's $(touch injected); certificate.crt")
          : "";
      if (caFile) await writeFile(caFile, certificate);
      await writeFile(join(directory, "sudo"), '#!/bin/bash\nexec "$@"\n', {
        mode: 0o755,
      });
      await writeFile(
        join(directory, "curl"),
        `#!/bin/bash
set -eu
printf '%s\\0' "$@" > curl.args
while (($#)); do
  case "$1" in
    --cacert) cp "$2" curl.ca; shift ;;
    --output) cp installer.sh "$2"; shift ;;
  esac
  shift
done
exit "$CURL_EXIT"
`,
        { mode: 0o755 },
      );
      await writeFile(
        join(directory, "installer.sh"),
        `#!/bin/bash
set -eu
printf '%s\\0' "$@" > installer.args
while (($#)); do
  if [[ $1 == --ca-file ]]; then cp "$2" installer.ca; fi
  shift 2
done
`,
      );
      const command = sparkInstallCommand(
        `${panel}/`,
        "testtoken",
        caFile,
        trust === "generated" ? certificate : "",
      );
      assert.doesNotMatch(command, /[\r\n]/);
      if (trust === "generated") {
        const encoded = Buffer.from(certificate).toString("base64");
        assert.equal(command.split(encoded).length, 2);
      }
      const execute = (exit: number) =>
        spawnSync("/bin/bash", ["-c", command], {
          cwd: directory,
          env: {
            PATH: `${directory}:/usr/bin:/bin`,
            TMPDIR: directory,
            CURL_EXIT: String(exit),
          },
          encoding: "utf8",
        });
      const args = async (name: string) =>
        (await readFile(join(directory, name), "utf8"))
          .split("\0")
          .slice(0, -1);
      const absent = (path: string) =>
        assert.rejects(readFile(path), { code: "ENOENT" });

      // Even if a failed transfer leaves a script behind, never execute it.
      const failed = execute(60);
      assert.equal(failed.status, 60, failed.stderr);
      await absent(join(directory, "installer.args"));
      const failedCurl = await args("curl.args");
      await absent(failedCurl[failedCurl.indexOf("--output") + 1]!);

      const result = execute(0);
      assert.equal(result.status, 0, result.stderr);
      const curl = await args("curl.args");
      const option = (name: string) => {
        const index = curl.indexOf(name);
        assert.notEqual(index, -1, name);
        return curl[index + 1]!;
      };
      assert.equal(curl[0], "-q", "do not load a user curl configuration");
      assert.equal(option("--proto"), "=https");
      assert.equal(option("--proto-redir"), "=https");
      assert.equal(option("--max-redirs"), "0");
      assert.ok(!curl.includes("-k") && !curl.includes("--insecure"));
      assert.deepEqual(
        curl.filter((arg) => /^https?:/.test(arg)),
        [`${panel}/spark/install.sh`],
      );
      const expected = ["--panel", panel, "--token", "testtoken"];
      if (trust === "system") {
        assert.ok(!curl.includes("--cacert"));
      } else {
        const ca = option("--cacert");
        expected.push("--ca-file", ca);
        for (const file of ["curl.ca", "installer.ca"]) {
          assert.equal(
            await readFile(join(directory, file), "utf8"),
            certificate,
          );
        }
        if (trust === "generated") await absent(ca);
        else {
          assert.equal(ca, caFile);
          assert.equal(await readFile(caFile, "utf8"), certificate);
        }
      }
      assert.deepEqual(await args("installer.args"), expected);
      await absent(option("--output"));
      await absent(join(directory, "injected"));
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  },
);

test("command and installer require a single HTTPS agent origin", () => {
  assert.equal(validAgentAddress(panel), true);
  for (const value of [
    "http://192.168.1.10:8443",
    "https://user:pass@agents.test",
    "https://agents.test/spark",
    "https://agents.test/spark/..",
    "https://agents.test?token=secret",
    "https://agents.test#fragment",
    "https://{agents,other}.test",
    "https://agents.test\nwhoami",
    "invalid",
  ]) {
    assert.equal(validAgentAddress(value), false);
    assert.equal(sparkInstallCommand(value, "token", ""), "");
    assert.match(preflight(value).stderr, /HTTPS agent address/);
  }
  for (const source of ["http://panel.test", "https://panel.test"]) {
    assert.match(preflight(panel, "--source", source).stderr, /Unknown option/);
  }
});

test("invalid credentials or CA paths cannot become a shell command", () => {
  assert.match(preflight(panel, "--ca-file", "ca.pem").stderr, /absolute path/);
  assert.equal(sparkInstallCommand(panel, "token", "ca.pem"), "");
  assert.equal(sparkInstallCommand(panel, "token", "/tmp/a\ncommand"), "");
  assert.equal(sparkInstallCommand(panel, "token; whoami", ""), "");
  const mixed = `${certificate}-----BEGIN PRIVATE KEY-----\nsecret\n`;
  assert.equal(sparkInstallCommand(panel, "token", "", mixed), "");
});
