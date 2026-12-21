import i18n from "../i18n";
import { routeRegistry, type PageID } from "./routeRegistry";

export const navigation = (Object.keys(routeRegistry) as PageID[]).map(
  (id) => ({
    id,
    get label() {
      return i18n.t(`common.${id}`);
    },
    icon: id,
  }),
);

export type NavigationItem =
  | (typeof navigation)[number]
  | { id: "extension"; path: string; label: string; icon: "plugins" };
export type NavigationIcon = NavigationItem["icon"];

export function getCurrentPage(route: string): NavigationItem {
  const path = route.split("?")[0]!;
  const id = path.split("/")[0];
  if (id === "extension")
    return { id, path, label: i18n.t("plugins.extension"), icon: "plugins" };
  return navigation.find((item) => item.id === id) ?? navigation[0]!;
}
