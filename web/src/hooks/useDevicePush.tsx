import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useTranslation } from "react-i18next";
import { ToggleSwitch } from "../components/forms/ToggleSwitch";
import { Button } from "../components/forms/Button";
import "./device-push.css";
import { FormField } from "../components/forms/FormField";
import {
  disablePush,
  enablePush,
  deviceOptedOut,
  installed,
  setDeviceOptOut,
  supportsPush,
} from "../api/devicePush";

type State =
  | "unsupported"
  | "pending"
  | "blocked"
  | "ready"
  | "enabled"
  | "off"
  | "dismissed"
  | "error";
const Context = createContext<{
  state: State;
  enable: () => void;
  disable: () => void;
} | null>(null);
// A new authenticated tree must not race an old tree's browser-side subscribe/unsubscribe.
let queued: Promise<void> = Promise.resolve();

export function DevicePushProvider({
  user,
  children,
}: {
  user: number | null;
  children: ReactNode;
}) {
  return user !== null && installed() ? (
    <InstalledProvider key={user} user={user}>
      {children}
    </InstalledProvider>
  ) : (
    children
  );
}

function InstalledProvider({
  user,
  children,
}: {
  user: number;
  children: ReactNode;
}) {
  const [state, setState] = useState<State>("pending");
  const { t } = useTranslation();
  const [offer, setOffer] = useState(false);
  const active = useRef<AbortController | null>(null);
  const run = useCallback(
    (operation: (signal: AbortSignal) => Promise<State>) => {
      const signal = active.current?.signal;
      if (!signal || signal.aborted) return;
      setState("pending");
      queued = queued.then(async () => {
        try {
          signal.throwIfAborted();
          const next = await operation(signal);
          signal.throwIfAborted();
          setState(next);
        } catch {
          if (!signal.aborted) setState("error");
        }
      });
    },
    [],
  );
  useEffect(() => {
    const controller = new AbortController();
    active.current = controller;
    run(async (signal) => {
      if (!supportsPush()) return "unsupported";
      if (deviceOptedOut()) await disablePush(signal);
      if (Notification.permission === "denied") return "blocked";
      if (deviceOptedOut()) return "off";
      if (Notification.permission !== "granted") {
        if (!localStorage.getItem("campfire.push.offered")) {
          localStorage.setItem("campfire.push.offered", "1");
          setOffer(true);
        }
        return "ready";
      }
      await enablePush(user, signal);
      return "enabled";
    });
    return () => controller.abort();
  }, [run, user]);
  function enable() {
    // Keep requestPermission in the click handler, before the first await.
    const permission =
      Notification.permission === "default"
        ? Notification.requestPermission()
        : Promise.resolve(Notification.permission);
    run(async (signal) => {
      const answer = await permission;
      signal.throwIfAborted();
      if (answer === "denied") return "blocked";
      if (answer !== "granted") return "dismissed";
      setDeviceOptOut(false);
      await enablePush(user, signal);
      return "enabled";
    });
  }
  function disable() {
    run(async (signal) => {
      setDeviceOptOut(true);
      await disablePush(signal);
      return "off";
    });
  }
  return (
    <Context.Provider value={{ state, enable, disable }}>
      {children}
      {offer && state === "ready" && (
        <aside className="device-push-offer" aria-label={t("devicePush.title")}>
          <p>{t("devicePush.offer")}</p>
          <div>
            <Button variant="primary" onClick={enable}>
              {t("devicePush.accept")}
            </Button>
            <Button onClick={disable}>{t("devicePush.later")}</Button>
          </div>
        </aside>
      )}
    </Context.Provider>
  );
}

export function DevicePushControl() {
  const push = useContext(Context);
  const { t } = useTranslation();
  if (!push) return null;
  const { state, enable, disable } = push;
  return (
    <section aria-label={t("devicePush.title")}>
      <FormField
        label={t("devicePush.title")}
        description={<span role="status">{t(`devicePush.${state}`)}</span>}
      >
        <ToggleSwitch
          aria-label={t("devicePush.title")}
          checked={state === "enabled"}
          disabled={["blocked", "unsupported", "pending"].includes(state)}
          onChange={state === "enabled" ? disable : enable}
        />
      </FormField>
    </section>
  );
}
