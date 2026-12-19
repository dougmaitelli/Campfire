import { ChevronDown } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";
import "./collapsible-panel.css";

export function CollapsiblePanel({
  title,
  icon,
  count,
  tone,
  className,
  children,
  ...props
}: ComponentProps<"details"> & {
  title: string;
  icon: ReactNode;
  count?: number;
  tone?: "warning";
}) {
  return (
    <details
      aria-label={title}
      {...props}
      className={["collapsible-panel", "page-inset", className]
        .filter(Boolean)
        .join(" ")}
      data-tone={tone}
    >
      <summary>
        {icon}
        {title}
        {count !== undefined && (
          <span className="collapsible-panel-count">{count}</span>
        )}
        <ChevronDown
          className="collapsible-panel-chevron"
          size={18}
          aria-hidden="true"
        />
      </summary>
      {children}
    </details>
  );
}
