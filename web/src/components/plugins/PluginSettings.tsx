import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type {
  Plugin,
  PluginConfiguration,
  PluginSetting,
} from "../../api/plugins";
import type { Server } from "../../api/servers";
import { CheckboxField } from "../forms/CheckboxField";
import { Fieldset } from "../forms/Fieldset";
import { FormField } from "../forms/FormField";
import { Textarea } from "../forms/Textarea";
import { TextInput } from "../forms/TextInput";
import { ToggleSwitch } from "../forms/ToggleSwitch";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { InlineMessage } from "../status/InlineMessage";
import {
  PluginDelegationWarning,
  PluginPageWarning,
  PluginProvider,
} from "./PluginAccess";
import {
  AUTH_CLIENT_ID_KEY,
  campfireFields,
  hasServerTriggers,
  pluginFields,
  usesServerScope,
  WEBHOOK_KEY,
} from "./pluginFields";

function SettingField({
  setting,
  plugin,
  conflict,
  markShared,
}: {
  setting: PluginSetting;
  plugin: Plugin;
  conflict: boolean;
  markShared?: boolean;
}) {
  const { t } = useTranslation();
  const [clear, setClear] = useState(false);
  const [multiline, setMultiline] = useState(false);
  const { key, type, description, required } = setting;
  const fieldLabel = setting.label ?? key;
  const label = markShared
    ? t("plugins.sharedSetting", { label: fieldLabel })
    : fieldLabel;
  const name = `setting.${key}`;
  const secret = type === "secret";
  const requiredNow = required && plugin.state === "enabled";
  const configured = secret && plugin.configured_secrets?.includes(key);
  const value =
    !secret && Object.hasOwn(plugin.settings, key) ? plugin.settings[key] : "";
  const text = String(value ?? "");

  // Password inputs silently strip line breaks before the change event.
  function rejectMultiline(event: { preventDefault(): void }, text: string) {
    if (!/[\r\n\u2028\u2029]/.test(text)) return;
    event.preventDefault();
    setMultiline(true);
  }

  return (
    <div className="form-stack form-stack-compact">
      <FormField
        label={label}
        error={multiline && t("plugins.multilineSecret")}
        description={[
          description,
          required && t("plugins.required"),
          configured && t("plugins.keepSecret"),
        ]
          .filter(Boolean)
          .join(" ")}
      >
        {type === "boolean" ? (
          <ToggleSwitch
            name={name}
            defaultChecked={value === true}
            disabled={conflict}
            aria-label={label}
          />
        ) : key === AUTH_CLIENT_ID_KEY ? (
          <TextInput
            type="text"
            name={name}
            defaultValue={text}
            required
            readOnly={conflict}
            autoComplete="off"
          />
        ) : type === "string" ? (
          <Textarea
            name={name}
            defaultValue={text}
            required={requiredNow}
            rows={2}
            readOnly={conflict}
            autoComplete="off"
          />
        ) : secret ? (
          <TextInput
            name={name}
            type="password"
            required={requiredNow && !configured}
            disabled={clear}
            readOnly={conflict}
            autoComplete="new-password"
            onPaste={(event) =>
              rejectMultiline(event, event.clipboardData.getData("text/plain"))
            }
            onDrop={(event) =>
              rejectMultiline(event, event.dataTransfer.getData("text/plain"))
            }
            onBeforeInput={(event) => rejectMultiline(event, event.data)}
            onChange={({ currentTarget }) => {
              setMultiline(false);
              if (key !== WEBHOOK_KEY) return;
              const { value } = currentTarget;
              const bytes =
                value.length > 4096
                  ? value.length
                  : new TextEncoder().encode(value).length;
              currentTarget.setCustomValidity(
                value && (bytes < 32 || bytes > 4096)
                  ? t("plugins.webhookKeyLength")
                  : "",
              );
            }}
          />
        ) : (
          <TextInput
            name={name}
            type="text"
            inputMode="numeric"
            pattern="[+\-]?[0-9]+"
            maxLength={4096}
            defaultValue={text}
            required={requiredNow}
            readOnly={conflict}
            autoComplete="off"
          />
        )}
      </FormField>
      {configured && !requiredNow && (
        <CheckboxField
          name={`clear.${key}`}
          tone="danger"
          checked={clear}
          disabled={conflict}
          onChange={(event) => {
            setClear(event.currentTarget.checked);
            setMultiline(false);
          }}
        >
          {t("plugins.clearSecret", { label })}
        </CheckboxField>
      )}
    </div>
  );
}

export function PluginSettings({
  plugin,
  servers,
  automatic,
  checking,
  formID,
  busy,
  conflict,
  onChange,
  onSave,
}: {
  plugin: Plugin;
  servers: Server[];
  automatic: boolean | undefined;
  checking: boolean;
  formID: string;
  busy: boolean;
  conflict: boolean;
  onChange: () => void;
  onSave: (change: PluginConfiguration) => void;
}) {
  const { t } = useTranslation();
  const managed = campfireFields(plugin.manifest);
  const scoped = usesServerScope(plugin);
  const { actions, pages } = plugin.manifest;
  const packageFields = plugin.manifest.settings?.map((setting) => (
    <SettingField
      key={setting.key}
      setting={setting}
      plugin={plugin}
      conflict={conflict}
      markShared={managed.length > 0}
    />
  ));
  const edited = useRef(new Set<string>());
  const [daily, setDaily] = useState<boolean>();
  // The rejected selection can include newly checked servers that were
  // never part of the saved grants.
  const [submitted, setSubmitted] = useState(plugin.server_ids);
  const missing = submitted?.filter(
    (id) => !servers.some((server) => server.id === id),
  );
  function save(form: HTMLFormElement) {
    const data = new FormData(form);
    // Keep untouched values verbatim: controls normalize line endings and
    // cannot distinguish an unset optional switch from an explicit false.
    const settings = { ...plugin.settings };
    for (const { type, key, required } of pluginFields(plugin.manifest)) {
      const name = `setting.${key}`;
      if (type === "secret") {
        // Omission preserves the saved secret. Only explicit removal clears it.
        const value = data.get(name) as string | null;
        if (data.has(`clear.${key}`)) settings[key] = "";
        else if (value) settings[key] = value;
      } else if (type === "boolean") {
        if (required || edited.current.has(name))
          settings[key] = data.has(name);
      } else if (edited.current.has(name)) {
        const value = data.get(name) as string;
        if (type === "string") settings[key] = value;
        else if (!value) delete settings[key];
        else {
          const n = Number(value);
          settings[key] = Number.isSafeInteger(n) ? n : BigInt(value);
        }
      }
    }
    const ids = data.getAll("server") as string[];
    setSubmitted(ids);
    onSave({ settings, server_ids: ids, automatic: daily });
  }
  return (
    <form
      id={formID}
      className="form-stack page-inset"
      onChange={(event) => {
        const field = event.target;
        if (
          field instanceof HTMLInputElement ||
          field instanceof HTMLTextAreaElement
        )
          edited.current.add(field.name);
        onChange();
      }}
      onSubmit={(event) => {
        event.preventDefault();
        if (!busy && !conflict) save(event.currentTarget);
      }}
    >
      <PluginProvider manifest={plugin.manifest} installation={plugin} />
      {plugin.state === "enabled" && plugin.manifest.auth_provider && (
        <InlineMessage tone="warning" role="alert">
          {t("plugins.liveAuthSettings")}
        </InlineMessage>
      )}
      <PluginPageWarning manifest={plugin.manifest} />
      {plugin.state === "enabled" && hasServerTriggers(plugin.manifest) && (
        <InlineMessage tone="info">
          {t(
            actions?.length
              ? "plugins.liveActionSettings"
              : "plugins.liveSettings",
          )}
        </InlineMessage>
      )}
      <Fieldset className="form-stack" disabled={busy}>
        {managed.length > 0 && (
          <Fieldset className="form-stack form-stack-compact">
            <legend>
              <strong>{t("plugins.campfireOnly")}</strong>
            </legend>
            {managed.map((setting) => (
              <SettingField
                key={setting.key}
                setting={setting}
                plugin={plugin}
                conflict={conflict}
              />
            ))}
          </Fieldset>
        )}
        {managed.length > 0 && packageFields?.length ? (
          <Fieldset
            className="form-stack"
            aria-describedby={`${formID}-package-help`}
          >
            <legend>
              <strong>{t("plugins.packageSettings")}</strong>
            </legend>
            <InlineMessage tone="warning" id={`${formID}-package-help`}>
              {t("plugins.packageSettingsHelp")}
            </InlineMessage>
            {packageFields}
          </Fieldset>
        ) : (
          packageFields
        )}
        {scoped && (
          <Fieldset
            className="form-stack form-stack-compact"
            disabled={conflict}
          >
            <legend>{t("common.servers")}</legend>
            <p className="field-help">
              {t(
                pages?.length
                  ? "plugins.pageScopeHelp"
                  : actions?.length
                    ? "plugins.actionScopeHelp"
                    : "plugins.scopeHelp",
              )}
            </p>
            <PluginDelegationWarning manifest={plugin.manifest} />
            {servers.length === 0 && (
              <p className="field-help">{t("plugins.noServers")}</p>
            )}
            {servers.map(({ id, name }) => (
              <CheckboxField
                key={id}
                name="server"
                value={id}
                defaultChecked={plugin.server_ids?.includes(id)}
              >
                {name} <span className="row-id">{id}</span>
              </CheckboxField>
            ))}
            {missing?.map((id) => (
              <InlineMessage key={id} tone="warning">
                {t("plugins.missingServer", { id })}
              </InlineMessage>
            ))}
          </Fieldset>
        )}
        {plugin.manifest.update_url && (
          <Fieldset
            className="form-stack form-stack-compact"
            disabled={conflict || checking}
          >
            <legend>{t("plugins.updates")}</legend>
            <DetailsList>
              <DetailItem label={t("plugins.updateURL")} id={`${formID}-url`}>
                {plugin.manifest.update_url}
              </DetailItem>
            </DetailsList>
            {automatic !== undefined || daily !== undefined ? (
              <>
                <CheckboxField
                  name="automatic"
                  aria-describedby={`${formID}-daily-help ${formID}-url`}
                  checked={daily ?? automatic}
                  onChange={(event) => setDaily(event.currentTarget.checked)}
                >
                  {t("plugins.automatic")}
                </CheckboxField>
                <p id={`${formID}-daily-help`} className="field-help">
                  {t("plugins.automaticHelp")}
                </p>
              </>
            ) : (
              <p className="field-help">{t("common.unavailable")}</p>
            )}
          </Fieldset>
        )}
      </Fieldset>
    </form>
  );
}
