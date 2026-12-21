import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ComponentProps,
} from "react";
import { ConfirmDialog } from "../components/layout/ConfirmDialog";

type Confirmation = Pick<
  ComponentProps<typeof ConfirmDialog>,
  "title" | "description" | "confirmLabel" | "danger" | "warning"
>;

export function useConfirmation() {
  return useConfirmationFor<Confirmation>((options) => options);
}

// Keep the request fixed, but derive its labels from the latest render.
export function useConfirmationFor<T extends object>(
  describe: (request: T) => Confirmation,
) {
  const [request, setRequest] = useState<T | null>(null);
  const pending = useRef<((confirmed: boolean) => void) | null>(null);

  const confirm = useCallback((next: T): Promise<boolean> => {
    if (pending.current) return Promise.resolve(false);
    return new Promise((resolve) => {
      pending.current = resolve;
      setRequest(next);
    });
  }, []);

  const finish = useCallback((confirmed: boolean) => {
    const resolve = pending.current;
    pending.current = null;
    setRequest(null);
    resolve?.(confirmed);
  }, []);

  useEffect(
    () => () => {
      pending.current?.(false);
      pending.current = null;
    },
    [],
  );

  return {
    confirm,
    dialog: request && (
      <ConfirmDialog
        {...describe(request)}
        busy={false}
        error={null}
        onClose={() => finish(false)}
        onConfirm={() => finish(true)}
      />
    ),
  };
}
