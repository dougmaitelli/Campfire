import { useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import {
  activeTheme,
  selectTheme,
  subscribeTheme,
  themes,
  type Theme,
} from "../../themes/theme";
import { FormField } from "./FormField";
import { Select } from "./Select";

export function ThemeField() {
  const { t } = useTranslation();
  const current = useSyncExternalStore(subscribeTheme, activeTheme);
  return (
    <FormField
      label={t("appearance.theme")}
      description={t("appearance.localPreference")}
    >
      <Select<Theme>
        id="profile-theme"
        value={current}
        onValueChange={selectTheme}
      >
        {themes.map((theme) => (
          <option key={theme} value={theme}>
            {t(`appearance.${theme}`)}
          </option>
        ))}
      </Select>
    </FormField>
  );
}
