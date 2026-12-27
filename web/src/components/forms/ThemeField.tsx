import { useEffect, useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import {
  activeTheme,
  catalogStatus,
  subscribeCatalog,
  retryThemeCatalog,
  selectTheme,
  subscribeTheme,
  installedThemes,
} from "../../themes/theme";
import { builtIns, defaultTheme } from "../../themes/builtins";
import type { ThemeKey } from "../../themes/catalog";
import { Button } from "./Button";
import { FormField } from "./FormField";
import { Select } from "./Select";

export function ThemeField() {
  const { t } = useTranslation();
  const current = useSyncExternalStore(subscribeTheme, activeTheme);
  const installed = useSyncExternalStore(subscribeCatalog, installedThemes);
  const status = useSyncExternalStore(subscribeCatalog, catalogStatus);
  useEffect(() => {
    retryThemeCatalog();
  }, []);
  const names = new Map<string, number>();
  for (const { name } of [...builtIns, ...installed])
    names.set(name, (names.get(name) ?? 0) + 1);
  return (
    <>
      <FormField
        label={t("appearance.theme")}
        description={t("appearance.localPreference")}
      >
        <Select<ThemeKey>
          id="profile-theme"
          value={current}
          onValueChange={selectTheme}
        >
          {builtIns.map(({ id, name }) => (
            <option key={id} value={id}>
              {id === defaultTheme
                ? t("appearance.defaultTheme", { name })
                : name}
            </option>
          ))}
          {installed.map((theme) => (
            <option key={theme.file} value={theme.file}>
              {names.get(theme.name)! > 1
                ? t("appearance.namedFile", {
                    name: theme.name,
                    file: theme.file,
                  })
                : theme.name}
            </option>
          ))}
        </Select>
      </FormField>
      {status === "failed" && (
        <div className="page-inset" role="status">
          <p>{t("appearance.catalogFailed")}</p>
          <Button type="button" onClick={retryThemeCatalog}>
            {t("appearance.retryCatalog")}
          </Button>
        </div>
      )}
    </>
  );
}
