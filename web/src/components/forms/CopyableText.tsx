import { useEffect, useRef, useState, type ReactNode } from "react";
import { Check, Copy } from "lucide-react";
import "./copyable-text.css";

export function CopyableText({
  value,
  children,
  copyLabel,
  copiedLabel,
  failedLabel,
  disabled = false,
  className,
}: {
  value: string;
  children?: ReactNode;
  copyLabel: string;
  copiedLabel: string;
  failedLabel: string;
  disabled?: boolean;
  className?: string;
}) {
  const [copiedValue, setCopiedValue] = useState<string | null>(null);
  const [failure, setFailure] = useState<{
    value: string;
    showFullValue: boolean;
  } | null>(null);
  const displayed = useRef<HTMLSpanElement>(null);
  const fullValue = useRef<HTMLElement>(null);
  const copied = copiedValue === value;
  const failed = failure?.value === value;
  const label = copied ? copiedLabel : copyLabel;
  useEffect(() => {
    if (failure?.value !== value) return;
    const text = fullValue.current ?? displayed.current;
    if (text) window.getSelection()?.selectAllChildren(text);
  }, [failure, value]);
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedValue(value);
      setFailure(null);
    } catch {
      setCopiedValue(null);
      setFailure({
        value,
        showFullValue: displayed.current?.textContent !== value,
      });
    }
  }
  return (
    <span className={["copyable-text", className].filter(Boolean).join(" ")}>
      <span className="copyable-text-value" ref={displayed}>
        {children ?? value}
      </span>
      <button
        type="button"
        className="copyable-text-button"
        aria-label={label}
        title={label}
        disabled={disabled}
        onClick={() => void copy()}
      >
        {copied ? (
          <Check size="1em" aria-hidden="true" />
        ) : (
          <Copy size="1em" aria-hidden="true" />
        )}
      </button>
      <span
        className={failed ? "copyable-text-error" : "visually-hidden"}
        role="status"
      >
        {failed ? failedLabel : copied ? copiedLabel : ""}
        {failed && failure.showFullValue && (
          <>
            <br />
            <code ref={fullValue} className="copyable-text-value">
              {value}
            </code>
          </>
        )}
      </span>
    </span>
  );
}
