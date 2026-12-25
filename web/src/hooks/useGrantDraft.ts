import { useCallback, useState } from "react";
import type { AccessGrant, DraftGrant, GrantSaved } from "../api/access";

export function useGrantDraft() {
  const [grants, setGrants] = useState<DraftGrant[]>([]);
  const [removedGrantIDs, setRemovedGrantIDs] = useState<number[]>([]);

  const resetGrants = useCallback((loaded: AccessGrant[]) => {
    setGrants(loaded);
    setRemovedGrantIDs([]);
  }, []);

  function changeGrants(next: DraftGrant[], removedID?: number) {
    setGrants(next);
    if (removedID)
      setRemovedGrantIDs((ids) =>
        ids.includes(removedID) ? ids : [...ids, removedID],
      );
  }

  // Record each success before the next write can fail. Only update the exact
  // submitted row, never a new draft loaded after access was revoked.
  const onGrantSaved: GrantSaved = (submitted, id) => {
    setGrants((draft) =>
      draft.map((grant) =>
        grant === submitted
          ? { ...grant, id: id ?? 0, removalNeedsReview: id === null }
          : grant,
      ),
    );
  };

  return { grants, removedGrantIDs, resetGrants, changeGrants, onGrantSaved };
}
