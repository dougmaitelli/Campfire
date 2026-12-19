import { Bot, ChevronDown, ExternalLink } from "lucide-react";
import { useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { CopyableText } from "../forms/CopyableText";
import "./mcp-setup.css";

const clients = ["Codex", "Claude Code", "other"] as const;
type Client = (typeof clients)[number];

function setupCommand(client: Exclude<Client, "other">, endpoint: string) {
  const url = `'${endpoint.replaceAll("'", "'\\''")}'`;
  if (client === "Codex") {
    return `codex mcp add campfire --url ${url} --bearer-token-env-var CAMPFIRE_TOKEN`;
  }
  // Keep the reference literal so Claude resolves it at startup, not the shell.
  return `claude mcp add --transport http --scope user campfire ${url} --header 'Authorization: Bearer \${CAMPFIRE_TOKEN}'`;
}

function panelEndpoint() {
  const { hostname, origin, protocol } = window.location;
  const loopback =
    hostname === "localhost" ||
    hostname === "[::1]" ||
    /^127(?:\.\d{1,3}){3}$/.test(hostname);
  return protocol === "https:" || (protocol === "http:" && loopback)
    ? `${origin}/mcp`
    : null;
}

function Snippet({ value, label }: { value: string; label: string }) {
  const { t } = useTranslation();
  return (
    <CopyableText
      className="mcp-snippet"
      value={value}
      copyLabel={label}
      copiedLabel={t("apiTokensDrawer.copied")}
      failedLabel={t("mcpSetup.copyFailed")}
    >
      <code>{value}</code>
    </CopyableText>
  );
}

export function MCPSetup({
  hidden,
  canCreate,
  onCreate,
}: {
  hidden: boolean;
  canCreate: boolean;
  onCreate: () => void;
}) {
  const { t } = useTranslation();
  const [client, setClient] = useState<Client>("Codex");
  const endpoint = panelEndpoint();
  return (
    <details className="mcp-setup page-inset" hidden={hidden}>
      <summary>
        <Bot size={20} aria-hidden="true" />
        {t("mcpSetup.title")}
        <ChevronDown size={18} aria-hidden="true" />
      </summary>
      {endpoint === null ? (
        <p className="mcp-https">{t("mcpSetup.https")}</p>
      ) : (
        <ol className="form-stack">
          <li>
            <strong>{t("mcpSetup.token")}</strong>
            <p>
              <Trans
                i18nKey="mcpSetup.scopes"
                values={{
                  view: t("permissionNames.server_view"),
                  notifications: t("permissionNames.notifications_read"),
                }}
              />
            </p>
            <Button size="small" disabled={!canCreate} onClick={onCreate}>
              {t("mcpSetup.create")}
            </Button>
          </li>
          <li>
            <strong>{t("mcpSetup.configure")}</strong>
            <div
              className="mcp-clients"
              role="group"
              aria-label={t("mcpSetup.client")}
            >
              {clients.map((name) => (
                <Button
                  key={name}
                  type="button"
                  size="small"
                  aria-pressed={client === name}
                  onClick={() => setClient(name)}
                >
                  {name === "other" ? t("mcpSetup.other") : name}
                </Button>
              ))}
            </div>
            {client === "other" ? (
              <>
                <p>{t("mcpSetup.connection")}</p>
                <Snippet value={endpoint} label={t("mcpSetup.copyEndpoint")} />
              </>
            ) : (
              <>
                <p>
                  <Trans
                    i18nKey="mcpSetup.instructions"
                    components={{ code: <code /> }}
                  />
                </p>
                <Snippet
                  value={setupCommand(client, endpoint)}
                  label={t("mcpSetup.copyCommand", { client })}
                />
              </>
            )}
            <p>{t("mcpSetup.verify")}</p>
            <a
              href="https://dougmaitelli.github.io/Campfire/mcp/"
              target="_blank"
              rel="noreferrer"
            >
              {t("mcpSetup.guide")}{" "}
              <ExternalLink size={14} aria-hidden="true" />
            </a>
          </li>
        </ol>
      )}
    </details>
  );
}
