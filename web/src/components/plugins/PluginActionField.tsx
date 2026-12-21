import { useTranslation } from "react-i18next";
import type { PluginActionSummary } from "../../api/plugins";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";

export function PluginActionField({
  actions,
  value,
  disabled,
  onChange,
}: {
  actions: PluginActionSummary[];
  value: PluginActionSummary | undefined;
  disabled: boolean;
  onChange: (id: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <FormField label={t("plugins.action")} description={value?.description}>
      <Select
        value={value?.id ?? ""}
        disabled={disabled}
        onValueChange={onChange}
      >
        <option value="" disabled>
          {t("plugins.chooseAction")}
        </option>
        {actions.map(({ id, name }) => (
          <option key={id} value={id}>
            {name} ({id})
          </option>
        ))}
      </Select>
    </FormField>
  );
}
