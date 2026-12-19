import { Bot, ChevronDown, ExternalLink } from "lucide-react";
import { useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { CopyableText } from "../forms/CopyableText";
import "./mcp-setup.css";

const clients = ["Codex", "Claude Code"] as const;
type Client = (typeof clients)[number];

function shellQuote(value: string) {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

function setupCommand(client: Client, endpoint: string, secret: string | null) {
  const url = shellQuote(endpoint);
  const prefix = secret
    ? `export CAMPFIRE_TOKEN=${shellQuote(secret)} && `
    : "";
  if (client === "Codex") {
    return `${prefix}codex mcp add campfire --url ${url} --bearer-token-env-var CAMPFIRE_TOKEN`;
  }
  // Keep the reference literal so Claude resolves it at startup, not the shell.
  return `${prefix}claude mcp add --transport http --scope user campfire ${url} --header 'Authorization: Bearer \${CAMPFIRE_TOKEN}'`;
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

export function MCPSetup({
  hidden,
  secret,
  canCreate,
  onCreate,
}: {
  hidden: boolean;
  secret: string | null;
  canCreate: boolean;
  onCreate: () => void;
}) {
  const { t } = useTranslation();
  const [client, setClient] = useState<Client>("Codex");
  const endpoint = panelEndpoint();
  const command = endpoint && setupCommand(client, endpoint, secret);
  return (
    <details className="mcp-setup page-inset" hidden={hidden}>
      <summary>
        <Bot size={20} aria-hidden="true" />
        {t("mcpSetup.title")}
        <ChevronDown size={18} aria-hidden="true" />
      </summary>
      {command === null ? (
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
                  {name}
                </Button>
              ))}
            </div>
            <p>
              <Trans
                i18nKey={
                  secret
                    ? "mcpSetup.instructionsWithToken"
                    : "mcpSetup.instructions"
                }
                components={{ code: <code /> }}
              />
            </p>
            <CopyableText
              key={secret ? "with-token" : "without-token"}
              className="mcp-snippet"
              value={command}
              copyLabel={t("mcpSetup.copyCommand", { client })}
              copiedLabel={t("apiTokensDrawer.copied")}
              failedLabel={t("mcpSetup.copyFailed")}
            >
              <code>{command}</code>
            </CopyableText>
            <p>
              {secret ? t("mcpSetup.verifyWithToken") : t("mcpSetup.verify")}
            </p>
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
