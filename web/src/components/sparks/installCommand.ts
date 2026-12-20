function quote(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

function agentOrigin(value: string): string {
  // Reject paths and credentials before URL can normalize them away.
  if (!/^https:\/\/[^/?#@\\\s]+\/?$/i.test(value)) return "";
  try {
    const url = new URL(value);
    if (!/^(?:[a-z0-9._-]+|\[[0-9a-f:.]+\])$/i.test(url.hostname)) return "";
    return url.port === "0" ? "" : url.origin;
  } catch {
    return "";
  }
}

export function validAgentAddress(value: string): boolean {
  return Boolean(agentOrigin(value));
}

export function validCAFile(value: string): boolean {
  const path = value.trim();
  return (
    (!path || path.startsWith("/")) &&
    !/[\r\n]/.test(value) &&
    !value.includes("\0")
  );
}

export function sparkInstallCommand(
  panel: string,
  token: string,
  caFile: string,
  serverCA = "",
): string {
  const origin = agentOrigin(panel);
  if (!origin || !/^[A-Za-z0-9]{1,256}$/.test(token) || !validCAFile(caFile))
    return "";
  const script = [
    "set -eu",
    "umask 077",
    "stage=$(mktemp -d)",
    `trap 'rm -rf -- "$stage"' EXIT`,
  ];
  if (serverCA) {
    // Only embed the generated public certificate, never a PEM key or bundle.
    if (
      !/^-----BEGIN CERTIFICATE-----\r?\n[A-Za-z0-9+/=\r\n]+-----END CERTIFICATE-----\r?\n?$/.test(
        serverCA,
      )
    )
      return "";
    script.push(
      'ca="$stage/agent-ca.pem"',
      `printf %s ${btoa(serverCA)} | base64 --decode > "$ca"`,
    );
  } else if (caFile.trim()) {
    script.push(
      `ca=${quote(caFile.trim())}`,
      '[[ -f "$ca" && -r "$ca" && -s "$ca" ]] || { echo "Cannot read the agent CA file." >&2; exit 1; }',
    );
  }

  const useCA = Boolean(serverCA || caFile.trim());
  script.push(
    `curl -q --globoff --fail --silent --show-error --proto =https --proto-redir =https --location --max-redirs 0 --connect-timeout 15 --max-time 60${useCA ? ' --cacert "$ca"' : ""} --output "$stage/install.sh" ${quote(`${origin}/spark/install.sh`)}`,
    `bash "$stage/install.sh" --panel ${quote(origin)} --token ${quote(token)}${useCA ? ' --ca-file "$ca"' : ""}`,
  );
  // Run the first download under the same account as the installer so a
  // root-readable CA works, and neither the CA nor script needs a shared file.
  return `sudo bash -c ${quote(script.join("; "))}`;
}
