import { APIError } from "../../api/client";
import { UnknownArchiveState } from "../../api/fileTypes";

// A lost response or server-side error after publication starts cannot prove
// whether files were saved. Both entry points must avoid a false failure/success.
export function publicationUnconfirmed(cause: unknown): boolean {
  return !(cause instanceof APIError) || cause.status >= 500;
}

// A reply with an unsupported state is not a lost acknowledgement: do not
// replay the request or resume polling. The caller can still cancel by ID.
export function archiveAcknowledgementLost(cause: unknown): boolean {
  return (
    !(cause instanceof UnknownArchiveState) && publicationUnconfirmed(cause)
  );
}
