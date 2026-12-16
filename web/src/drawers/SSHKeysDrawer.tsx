import { useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { addSSHKey, listSSHKeys, revokeSSHKey } from "../api/sshKeys";
import { useCollection } from "../hooks/useCollection";
import { useConfirmation } from "../hooks/useConfirmation";
import { Drawer } from "../components/layout/Drawer";
import { Button } from "../components/forms/Button";
import { FormField } from "../components/forms/FormField";
import { TextInput } from "../components/forms/TextInput";
import { Textarea } from "../components/forms/Textarea";
import { InlineMessage } from "../components/status/InlineMessage";
import { Table } from "../components/table/Table";

export function SSHKeysDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const keys = useCollection(listSSHKeys);
  const confirm = useConfirmation();
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const formID = useId();
  async function run(action: () => Promise<void>) {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : t("sshKeys.failed"));
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  async function revoke(id: number, name: string) {
    if (
      pending.current ||
      !(await confirm.confirm({
        title: t("sshKeys.revokeTitle"),
        description: t("sshKeys.confirm", { name }),
        confirmLabel: t("sshKeys.revoke"),
        danger: true,
      }))
    )
      return;
    await run(async () => {
      await revokeSSHKey(id);
      keys.remove(id);
    });
  }
  return (
    <Drawer
      title={t("sshKeys.title")}
      description={t("sshKeys.description")}
      busy={busy}
      onClose={onClose}
      footerLeft={
        <Button
          disabled={busy}
          onClick={
            adding
              ? () => {
                  setAdding(false);
                  setError("");
                }
              : onClose
          }
        >
          {t(adding ? "common.back" : "common.close")}
        </Button>
      }
      footerRight={
        adding ? (
          <Button
            form={formID}
            type="submit"
            variant="primary"
            loading={busy}
            disabled={busy || !name.trim() || !value.trim()}
          >
            {t("sshKeys.add")}
          </Button>
        ) : (
          <Button
            variant="primary"
            disabled={busy || !keys.hasLoaded}
            onClick={() => {
              setName("");
              setValue("");
              setError("");
              setAdding(true);
            }}
          >
            {t("sshKeys.add")}
          </Button>
        )
      }
    >
      {confirm.dialog}
      <div className="panel-content form-stack">
        {(error || keys.error) && (
          <InlineMessage role="alert">{error || keys.error}</InlineMessage>
        )}
        {adding ? (
          <form
            className="form-stack page-inset"
            id={formID}
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                if (value.includes("PRIVATE KEY-----"))
                  throw new Error(t("sshKeys.privateKeyError"));
                const key = await addSSHKey(name.trim(), value.trim());
                keys.upsert(key);
                setAdding(false);
                setValue("");
              });
            }}
          >
            <FormField label={t("common.name")}>
              <TextInput
                required
                autoFocus
                maxLength={100}
                value={name}
                disabled={busy}
                onChange={(e) => setName(e.target.value)}
              />
            </FormField>
            <FormField
              label={t("sshKeys.publicKey")}
              description={t("sshKeys.help")}
            >
              <Textarea
                required
                rows={3}
                maxLength={8192}
                spellCheck={false}
                autoComplete="off"
                value={value}
                disabled={busy}
                onChange={(e) => setValue(e.target.value)}
              />
            </FormField>
          </form>
        ) : (
          <Table
            aria-label={t("sshKeys.title")}
            resource={t("sshKeys.title")}
            loading={keys.loading}
            empty={!keys.items.length}
            emptyMessage={t("sshKeys.empty")}
          >
            <thead>
              <tr>
                <th scope="col">{t("common.name")}</th>
                <th scope="col" className="table-fit">
                  <span className="visually-hidden">{t("common.actions")}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {keys.items.map((key) => (
                <tr key={key.id}>
                  <td>
                    {key.name}
                    <span className="row-description">
                      <code>{key.fingerprint}</code>
                    </span>
                  </td>
                  <td>
                    <Button
                      variant="danger"
                      disabled={busy}
                      onClick={() => void revoke(key.id, key.name)}
                    >
                      {t("sshKeys.revoke")}
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </div>
    </Drawer>
  );
}
