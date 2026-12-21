import { useTranslation } from "react-i18next";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";

export function PluginField({
  options,
  value,
  disabled,
  onChange,
  onRefresh,
}: {
  options: { plugin_id: string; plugin_name: string }[];
  value: string | undefined;
  disabled: boolean;
  onChange: (id: string) => void;
  onRefresh: () => void;
}) {
  const { t } = useTranslation();
  return (
    <FormField
      label={t("plugins.plugin")}
      labelAction={{ label: t("common.refresh"), onClick: onRefresh, disabled }}
    >
      <Select value={value ?? ""} disabled={disabled} onValueChange={onChange}>
        <option value="" disabled>
          {t("plugins.choosePlugin")}
        </option>
        {options.map(({ plugin_id, plugin_name }) => (
          <option key={plugin_id} value={plugin_id}>
            {plugin_name} ({plugin_id})
          </option>
        ))}
      </Select>
    </FormField>
  );
}
