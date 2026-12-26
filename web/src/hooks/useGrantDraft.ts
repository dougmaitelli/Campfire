import { useCallback, useState } from "react";
import type { AccessGrant, DraftGrant, GrantSaved } from "../api/access";

export function useGrantDraft() {
  const [grants, setGrants] = useState<DraftGrant[]>([]);
  const [removedGrants, setRemovedGrants] = useState<DraftGrant[]>([]);

  const resetGrants = useCallback((loaded: AccessGrant[]) => {
    setGrants(loaded);
    setRemovedGrants([]);
  }, []);

  function changeGrants(next: DraftGrant[], removed?: DraftGrant) {
    if (removed?.id) setRemovedGrants((rows) => [...rows, removed]);
    if (removed || !removedGrants.length) {
      setGrants(next);
      return;
    }
    // Removing and re-adding a subject before saving edits the same grant.
    const restored = next.map((grant) => {
      if (grant.id) return grant;
      const previous = removedGrants.find(
        (row) => row.user_id === grant.user_id && row.role_id === grant.role_id,
      );
      if (!previous) return grant;
      return {
        ...grant,
        id: previous.id,
        originalAccessRoleID:
          previous.originalAccessRoleID ?? previous.access_role_id,
      };
    });
    setRemovedGrants(
      removedGrants.filter((row) => !restored.some(({ id }) => id === row.id)),
    );
    setGrants(restored);
  }

  // Record each success before the next write can fail. Only update the exact
  // submitted row, never a new draft loaded after access was revoked.
  const onGrantSaved: GrantSaved = (submitted, id) => {
    setGrants((draft) =>
      draft.map((grant) =>
        grant === submitted
          ? {
              ...grant,
              id: id ?? 0,
              originalAccessRoleID: grant.access_role_id,
              removalNeedsReview: id === null,
            }
          : grant,
      ),
    );
  };

  return { grants, removedGrants, resetGrants, changeGrants, onGrantSaved };
}
