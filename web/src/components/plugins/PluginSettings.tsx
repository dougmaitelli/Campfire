import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Plugin, PluginSetting } from "../../api/plugins";
import type { Server } from "../../api/servers";
import { CheckboxField } from "../forms/CheckboxField";
import { Fieldset } from "../forms/Fieldset";
import { FormField } from "../forms/FormField";
import { Textarea } from "../forms/Textarea";
import { TextInput } from "../forms/TextInput";
import { ToggleSwitch } from "../forms/ToggleSwitch";
import { InlineMessage } from "../status/InlineMessage";

function SettingField({
  setting,
  plugin,
  conflict,
}: {
  setting: PluginSetting;
  plugin: Plugin;
  conflict: boolean;
}) {
  const { t } = useTranslation();
  const [clear, setClear] = useState(false);
  const [multiline, setMultiline] = useState(false);
  const { key, type, description, required } = setting;
  const label = setting.label ?? key;
  const name = `setting.${key}`;
  const secret = type === "secret";
  const configured = secret && plugin.configured_secrets?.includes(key);
  const value =
    !secret && plugin.settings && Object.hasOwn(plugin.settings, key)
      ? plugin.settings[key]
      : "";
  const readOnly = plugin.state === "enabled";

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
          configured &&
            t(readOnly ? "plugins.configured" : "plugins.keepSecret"),
        ]
          .filter(Boolean)
          .join(" ")}
      >
        {type === "boolean" ? (
          <ToggleSwitch
            name={name}
            defaultChecked={value === "true"}
            disabled={conflict}
            aria-label={label}
          />
        ) : type === "string" ? (
          <Textarea
            name={name}
            defaultValue={value}
            required={required}
            rows={2}
            readOnly={conflict}
            autoComplete="off"
          />
        ) : secret ? (
          <TextInput
            name={name}
            type="password"
            required={required && !configured}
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
            onChange={() => setMultiline(false)}
          />
        ) : (
          <TextInput
            name={name}
            type="text"
            inputMode="numeric"
            pattern="[+\-]?[0-9]+"
            defaultValue={value}
            required={required}
            readOnly={conflict}
            autoComplete="off"
          />
        )}
      </FormField>
      {configured && !readOnly && (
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
  formID,
  busy,
  conflict,
  onChange,
  onSave,
}: {
  plugin: Plugin;
  servers: Server[];
  formID: string;
  busy: boolean;
  conflict: boolean;
  onChange: () => void;
  onSave: (settings: Record<string, string>, ids: string[]) => void;
}) {
  const { t } = useTranslation();
  const readOnly = plugin.state === "enabled";
  const edited = useRef(new Set<string>());
  const missing = plugin.server_ids?.filter(
    (id) => !servers.some((server) => server.id === id),
  );
  function save(form: HTMLFormElement) {
    const data = new FormData(form);
    // Keep untouched values verbatim: controls normalize line endings and
    // cannot distinguish an unset optional switch from an explicit false.
    const settings = { ...plugin.settings };
    for (const { type, key, required } of plugin.manifest.settings ?? []) {
      const name = `setting.${key}`;
      if (type === "secret") {
        // Omission preserves the saved secret. Only explicit removal clears it.
        const value = data.get(name) as string | null;
        if (data.has(`clear.${key}`)) settings[key] = "";
        else if (value) settings[key] = value;
      } else if (type === "boolean") {
        if (required || edited.current.has(name))
          settings[key] = String(data.has(name));
      } else if (edited.current.has(name))
        settings[key] = data.get(name) as string;
    }
    onSave(settings, data.getAll("server") as string[]);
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
        if (!readOnly && !busy && !conflict) save(event.currentTarget);
      }}
    >
      {readOnly && (
        <InlineMessage tone="info">{t("plugins.disableFirst")}</InlineMessage>
      )}
      <Fieldset className="form-stack" disabled={readOnly || busy}>
        {plugin.manifest.settings?.map((setting) => (
          <SettingField
            key={setting.key}
            setting={setting}
            plugin={plugin}
            conflict={conflict}
          />
        ))}
        <Fieldset className="form-stack form-stack-compact" disabled={conflict}>
          <legend>{t("common.servers")}</legend>
          <p className="field-help">{t("plugins.scopeHelp")}</p>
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
      </Fieldset>
    </form>
  );
}
