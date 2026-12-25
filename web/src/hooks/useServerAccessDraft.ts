import { useEffectEvent, useLayoutEffect, useState } from "react";
import {
  listUsers,
  readServerAccess,
  serverAccessOptions,
  type DraftGrant,
  type ServerAccess,
  type User,
} from "../api/access";
import { APIError } from "../api/client";
import { isServerNotFound } from "../api/servers";
import i18n from "../i18n";
import { canPerformPlatform } from "../permissions";
import { useAuthentication } from "./useAuthentication";
import { useGrantDraft } from "./useGrantDraft";

interface LoadedAccess {
  access: ServerAccess;
  users: User[];
  signal: AbortSignal;
}

interface AccessDraftOptions {
  serverID: string | undefined;
  createdID: string | undefined;
  canShare: boolean;
  copySignal: AbortSignal | undefined;
  stagedImport: boolean;
  onAccessDenied: ((cause: APIError) => void) | undefined;
  clearSaveError: () => void;
}

export function useServerAccessDraft({
  serverID,
  createdID,
  canShare,
  copySignal,
  stagedImport,
  onAccessDenied,
  clearSaveError,
}: AccessDraftOptions) {
  const { session } = useAuthentication();
  const admin = canPerformPlatform(session, "assignServerOwner");
  const [loaded, setLoaded] = useState<LoadedAccess | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Only an explicit retry switches from provisioning options to persisted
  // grants. Creating the server must not discard the draft being saved.
  const [attempt, setAttempt] = useState<{ id: string | undefined }>();
  const accessID = serverID ?? attempt?.id;
  const [selection, setSelection] = useState<number | null>(null);
  const [grantsDirty, setGrantsDirty] = useState(false);
  const { grants, removedGrantIDs, resetGrants, changeGrants, onGrantSaved } =
    useGrantDraft();

  // A new grant of authority must not revive the previous draft or removals.
  if (!canShare && (loaded || error || grantsDirty)) {
    setLoaded(null);
    setError(null);
    setSelection(null);
    setGrantsDirty(false);
    resetGrants([]);
  }

  const accessDenied = useEffectEvent((cause: APIError) =>
    onAccessDenied?.(cause),
  );
  useLayoutEffect(() => {
    if (!canShare) return;
    const controller = new AbortController();
    const signal = copySignal
      ? AbortSignal.any([controller.signal, copySignal])
      : controller.signal;
    void Promise.all([
      accessID
        ? readServerAccess(accessID, signal).catch((cause: unknown) => {
            if (
              !signal.aborted &&
              cause instanceof APIError &&
              (cause.status === 403 || isServerNotFound(cause))
            )
              accessDenied(cause);
            throw cause;
          })
        : serverAccessOptions(signal),
      admin ? listUsers(signal) : Promise.resolve([]),
    ])
      .then(([access, users]) => {
        if (signal.aborted) return;
        setLoaded({ access, users, signal });
        setSelection(null);
        resetGrants(access.grants);
        setGrantsDirty(false);
      })
      .catch((cause: unknown) => {
        if (!signal.aborted)
          setError(
            cause instanceof Error
              ? cause.message
              : i18n.t("serverDrawer.unableToLoadServerAccess"),
          );
      });
    return () => controller.abort();
  }, [
    canShare,
    admin,
    accessID,
    session?.user_id,
    attempt,
    resetGrants,
    copySignal,
  ]);

  const access = loaded?.access ?? null;
  const users = loaded?.users ?? [];
  // Provisioning options have no owner; ordinary creation assigns the creator.
  const baseline =
    access?.owner?.id ?? (accessID ? 0 : (session?.user_id ?? 0));
  const ownerID = admin ? (selection ?? baseline) : baseline;
  const owner = admin
    ? users.find((user) => user.id === ownerID)
    : access?.owner;
  const transferTo =
    admin && !copySignal && ownerID !== 0 && ownerID !== baseline
      ? ownerID
      : undefined;
  const dirty = grantsDirty || transferTo !== undefined;
  // Grants are written before a transfer. Copies assign the owner inline.
  const canGrant = (id: number | null) =>
    id !== ownerID && (transferTo === undefined || id !== baseline);
  const effectiveGrants = grants.filter((grant) => canGrant(grant.user_id));
  const validationError =
    error ??
    (!loaded ? i18n.t("serverDrawer.waitForServerAccessToLoad") : null);

  function onReviewRequired() {
    setLoaded(null);
    resetGrants([]);
    setSelection(null);
    // Block resubmission until a fresh access read, even for owner-only edits.
    setGrantsDirty(true);
    setError(i18n.t("accessGrantFields.reviewChanges"));
  }

  function onSaved(transferred?: ServerAccess) {
    if (!loaded || loaded.signal.aborted) return;
    setGrantsDirty(false);
    // Publication or restore can still fail after ownership has committed.
    if (transferred) {
      setLoaded({ ...loaded, access: transferred });
      setSelection(null);
      resetGrants(transferred.grants);
    }
  }

  return {
    step: {
      access,
      accessError: error,
      onRetry() {
        setError(null);
        clearSaveError();
        setAttempt({ id: createdID });
      },
      admin,
      existing: !!serverID,
      users,
      ownerID,
      onOwnerChange: setSelection,
      grantUsers:
        access?.subject_users.filter((user) => canGrant(user.id)) ?? [],
      previousOwner:
        transferTo === undefined
          ? undefined
          : access?.subject_users.find((user) => user.id === baseline),
      grants: effectiveGrants,
      onGrantsChange(next: DraftGrant[], removedID?: number) {
        // Keep hidden rows in the raw draft in case the transfer is reversed.
        const hidden = grants.filter((grant) => !canGrant(grant.user_id));
        changeGrants([...hidden, ...next], removedID);
        setGrantsDirty(true);
      },
    },
    validate: () => validationError,
    saveError: canShare && dirty ? validationError : null,
    copyOwnerID: copySignal && admin ? ownerID : undefined,
    review: canShare && loaded ? { owner, grants: effectiveGrants } : null,
    pending:
      canShare && dirty && loaded
        ? {
            // Staged imports own their submission beyond the route lifetime.
            signal: stagedImport ? undefined : loaded.signal,
            onReviewRequired,
            grants: effectiveGrants,
            removedGrantIDs,
            onGrantSaved,
            transferTo,
            onSaved,
          }
        : null,
  };
}
