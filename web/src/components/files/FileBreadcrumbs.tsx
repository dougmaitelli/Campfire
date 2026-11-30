import type { HTMLAttributes } from "react";
import { NavigationIcon } from "../navigation/NavigationIcon";

export function FileBreadcrumbs({
  directory,
  rootLabel,
  label,
  disabled,
  onNavigate,
  targetProps,
}: {
  directory: string;
  rootLabel: string;
  label: string;
  disabled?: boolean;
  onNavigate: (path: string) => void;
  targetProps?: (path: string) => HTMLAttributes<HTMLElement>;
}) {
  const parts = directory.split("/").filter(Boolean);
  return (
    <nav className="file-breadcrumbs" aria-label={label}>
      <button
        type="button"
        {...targetProps?.("/")}
        className="file-breadcrumb"
        title={rootLabel}
        disabled={disabled}
        aria-current={parts.length === 0 ? "location" : undefined}
        onClick={() => onNavigate("/")}
      >
        <NavigationIcon name="folder" />
        {rootLabel}
      </button>
      {parts.map((part, index) => {
        const path = `/${parts.slice(0, index + 1).join("/")}/`;
        return (
          <span className="file-breadcrumb-segment" key={path}>
            <span aria-hidden="true">/</span>
            <button
              type="button"
              {...targetProps?.(path)}
              className="file-breadcrumb"
              disabled={disabled}
              aria-current={index === parts.length - 1 ? "location" : undefined}
              onClick={() => onNavigate(path)}
            >
              {part}
            </button>
          </span>
        );
      })}
    </nav>
  );
}
