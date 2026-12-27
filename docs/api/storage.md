---
title: Files and backups API
description: Browse game files, safely update content, transfer binary data, and work with Campfire backups.
---

Paths are relative to `/api/v1`. Game file paths are rooted at the server's data directory. For example, `/server.properties` refers to a file in that directory. Use `/` for the root. Directory paths in responses end with a slash.

## Files

Spark's file-management capability (`server.files.v2`) includes uploads and downloads, file and folder copying, archive creation and extraction (including ZIP creation and additional tar formats), filename and content search, checksums, folder sizes, archive browsing and progress tracking, extraction conflict resolution, and ordinary and recursive chmod. Copy, folder size measurement, and recursive chmod require safe directory traversal on the Spark host. If it is unavailable, those operations fail without disabling the other file operations. Capabilities do not replace the caller's server scopes.

| Method and path                    | Required server scope  | Request and result                                                                                                                                                |
| ---------------------------------- | ---------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /servers/{id}/files`          | `server.files.read`    | Optional `path` query parameter. Returns `server_id`, `path`, and `entries` when present. Entries include `name`, `kind`, byte `size`, `mode`, and `modified_at`. |
| `GET /servers/{id}/files/download` | `server.files.read`    | Set `path` to a file. Returns raw bytes as an attachment.                                                                                                         |
| `GET /servers/{id}/files/limits`   | `server.files.write`   | Returns `max_upload_bytes` for this deployment.                                                                                                                   |
| `POST /servers/{id}/files`         | Depends on `operation` | Send a file operation object. Returns a file result such as a listing, base64 `data`, a new `revision`, or an `upload_id`.                                        |

For example, `GET /api/v1/servers/example-survival/files/download?path=%2Fserver.properties` returns the contents of `/server.properties` as `application/octet-stream`. The `Content-Disposition` header supplies the download filename.

### File operations

For `POST /servers/{id}/files`, the URL selects the server. The panel sets the upload limit and identifies the caller for archive sessions. Do not include `server_id`, `upload_limit`, `compression_owner`, or `extraction_owner` in the request body; these fields return `400 Bad Request`.

| Scope                 | Values of `operation`                                                                                                          | Inputs                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| --------------------- | ------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `server.files.read`   | `list`, `search`, `stat`, `read`, `read.chunk`, `checksum`, `archive.browse`, `disk.usage`                                     | Supply `path`. `disk.usage` returns cached or freshly measured immediate folder entries with optional `folder_bytes` and a response-level `refresh_after_ms` hint. Browser listings can include last-known folder totals; file sizes are never taken from this cache. `size_partial: true` marks a lower bound (or unknown if bytes are absent); `incomplete: true` marks a partial scan. `checksum` returns the lowercase hexadecimal `sha256` for a single regular file without returning its contents. `archive.browse` returns read-only `entries` with archive-relative names, file or directory kinds, and byte sizes; it has no extraction destination. `read` returns base64 `data` and a content `revision`. For `read.chunk`, see inputs below. For `search`, supply a literal fragment in `query`. Set `search_contents: true` to match text instead of filenames and receive the first match per file in `match.line` (one-based) and `match.excerpt`. In both modes, entry names are relative to `path`, and `incomplete: true` indicates a partial scan. |
| `server.files.write`  | `write`, `mkdir`, `rename`, `copy`, `chmod`                                                                                    | `write` takes `path` and base64 `data`. For a rename supply `destination`. `copy` also requires `server.files.read`; supply a source `path` and a fresh `destination` (including the new name). For chmod send an integer `mode` (0–511). Add `recursive: true` only for a directory to apply that mode to it and its contents; this requires an explicit mode.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `server.files.write`  | `upload.begin`, `upload.chunk`, `upload.commit`, `upload.cancel`                                                               | Stage a file at `path` using the chunk sequence below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `server.files.write`  | `compress`, `extract`                                                                                                          | Compress selected `paths` into an archive or extract an archive at `path` to `destination`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `server.files.write`  | `compress.start`, `compress.status`, `compress.cancel`, `extract.start`, `extract.status`, `extract.resolve`, `extract.cancel` | Track a long-running archive operation using its `compression` or `extraction` object. Resolution answers an extraction conflict.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `server.files.delete` | `delete`                                                                                                                       | Delete the file or directory at `path`. The browser sends `expected_kind` (`file` or `directory`), which Spark checks as part of `server.files.v2`. A file confirmation cannot remove a directory.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |

For bounded browser navigation, send `list` with `"browse":{}`. The result may
contain `incomplete: true`. To include a particular direct child in the window,
send `"browse":{"reveal":"settings.json"}`. Browser listing and search share a
maximum folder depth of 64 below the data root. Clients requiring a complete
listing should omit `browse`; an oversized directory then returns a limit error.

For `write` and `upload.begin`, choose one of these HTTP preconditions or omit both for an unconditional request. Do not include `revision` in either JSON body.

- **Edit an existing file:** send `If-Match: "<revision>"` including the double quotes. Use the content `revision` from `read` for `write`, or the metadata `revision` from `stat` for `upload.begin`.
- **Create only:** send `If-None-Match: *` to avoid replacing an existing file.

A failed precondition returns `412 Precondition Failed` (`file_conflict`). Check the destination again before retrying. Empty, malformed, repeated, or combined headers return `400`, as does a body `revision`.

For a chunked download, post these operations to the same files endpoint:

1. Send `stat` with `path`. Save the file's byte `size` and metadata `revision`, not the content revision from `read`.
2. Send `read.chunk` with the same `path`, the `stat` revision in `revision`, and `offset` starting at zero. Decode the base64 `data` and advance `offset` by the decoded byte count until it reaches the file size. Each response contains at most 1 MiB before encoding.
3. On `409 Conflict`, discard the partial download and restart with `stat` to avoid combining different versions.

For a chunked upload, post these operations to the same files endpoint in order:

1. Send `upload.begin` with `path`, byte `size`, and the optional HTTP precondition described above. Save the returned `upload_id`.
2. Send `upload.chunk` with the same `path`, `upload_id`, `offset`, and base64 `data`. Start at offset zero and advance by the decoded byte count. Limit each chunk to 1 MiB before encoding.
3. Send `upload.commit` with `path` and `upload_id` to publish the complete file. If the destination changed after `upload.begin`, commit returns `409 Conflict` even if you began without a precondition. Use `upload.cancel` to abandon staging. If the commit response is lost, inspect the destination before starting over.

## Backups and retention

A library entry has an `id`, a server-side archive `name`, and an editable `display_name`. Use `id` in library URLs and `name` in per-server URLs and restore requests. To create a backup, use [server actions](/Campfire/api/servers/#configuration-and-lifecycle). To restore one, follow the [API restore sequence](/Campfire/api/guide/#restore-a-backup).

| Method and path                       | Required scope                        | Request and result                                                                                                                           |
| ------------------------------------- | ------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /servers/{id}/backups`           | `server.backups.read`                 | Lists server `entries`, including archive names, sizes, and available storage metadata.                                                      |
| `GET /servers/{id}/backups/{name}`    | `server.backups.download`             | Streams an `application/gzip` archive.                                                                                                       |
| `PATCH /servers/{id}/backups/{name}`  | `server.backups.create`               | Send `display_name`, `pinned`, or both. Returns updated metadata.                                                                            |
| `DELETE /servers/{id}/backups/{name}` | `server.backups.delete`               | Deletes all copies by default. Returns `202` with `{"state":"deleting"}`.                                                                    |
| `GET /servers/{id}/backup-policy`     | `server.configure`                    | Returns `policy` and `s3_available`.                                                                                                         |
| `PUT /servers/{id}/backup-policy`     | `server.configure`                    | Send the policy object itself, including `storage`, local and remote retention settings, and `savedata` retention. Returns the saved policy. |
| `GET /backups`                        | Filtered by archive access            | Array of visible library archives. Each has `can_download`, `can_edit`, `can_delete`, and `can_create_server`.                               |
| `GET /backups/{backupID}`             | `server.backups.download` on archive  | Streams the library archive.                                                                                                                 |
| `PATCH /backups/{backupID}`           | `server.backups.create` on archive    | Send `display_name` or `pinned`. Returns updated metadata.                                                                                   |
| `DELETE /backups/{backupID}`          | `server.backups.delete` on archive    | Deletes all copies. Returns `202`.                                                                                                           |
| `POST /backups/{backupID}/prepare`    | Archive download and `servers.create` | Prepare an existing library backup for server creation. Returns an import preview with a `token`.                                            |

Set `local_preset` and `remote_preset` independently at the top level for full backups and inside `savedata` for save-data backups. An empty or omitted preset uses that location’s count and age limits. `daily_3` and `daily_7` keep 3 or 7 daily recovery points. `weekly` keeps 7 daily and 4 weekly points; `monthly` keeps 7 daily, 4 weekly and 3 monthly points. Numeric limits do not apply to a location while its preset is active. These settings apply regardless of how a backup was created.

Linked archives use the original server's access rules. Independent library archives use archive ownership and account permissions. See [backup modes and storage policy](/Campfire/server-backups/) for the meaning of each retention setting.

### Delete a backup or one copy

To delete just one copy, use `DELETE /servers/{id}/backups/{name}?storage=local` or `?storage=s3`. Check that the other copy exists first. Deleting the S3 copy also prevents automatic re-upload of that archive.

**Omitting `storage` deletes all copies.** The library route `DELETE /backups/{backupID}` always deletes all copies, even for a linked archive. It ignores `storage`.

A pinned backup returns `409 Conflict` on either delete route. **Download and verify any copy you need before unpinning.** Unpinning makes both copies of a linked backup eligible for [retention cleanup](/Campfire/server-backups/#name-and-pin-snapshots) again. To unpin, send `{"pinned":false}` with `PATCH` to the same archive URL without the query string. This requires `server.backups.create`.

## Import a portable archive

Use the same authenticated account throughout the upload. The short-lived import `token` identifies this upload in the URL. Continue sending the personal API token in the authorization header.

| Step                       | Method and path                             | Request and result                                                                                                                                                                                                                                                  |
| -------------------------- | ------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Begin                      | `POST /backup-imports`                      | Send byte `size` and optional archive `name`. Set `server_id` for an existing server (`server.backups.create`). Omit it for a library upload (`servers.create`). For storage only, set `store_only: true` and omit `server_id`. Returns `201` with `{"token":"…"}`. |
| Upload                     | `POST /backup-imports/{token}/chunks`       | Send base64 `data` and byte `offset`. Start at zero and advance by each chunk's decoded size (at most 1 MiB). Returns `200` and `{}`.                                                                                                                               |
| Inspect                    | `POST /backup-imports/{token}/inspect`      | Inspect the complete archive. Returns `token`, `mode`, `configuration`, `ember`, `import_ember`, and `backup_id` when available. A library upload is stored at this step.                                                                                           |
| Publish to existing server | `POST /servers/{id}/backup-imports/{token}` | Requires `server.backups.create`. Returns `201` with the resulting archive `name`. Restoring it is a separate server action.                                                                                                                                        |
| Release import             | `DELETE /backup-imports/{token}`            | Release the temporary import.                                                                                                                                                                                                                                       |

Uploads and prepared library archives share a limit of **two sessions per account**
and **eight panel-wide**. Sessions expire after **one hour**. Release the token
with `DELETE /backup-imports/{token}` after a storage-only inspection, after
successful publication, or when abandoning the import. This frees the session
without deleting a stored library archive or a published server backup.

### Restore to a new server

Begin without `server_id` or `store_only`, then upload and inspect the archive.
You can also start with a prepared library archive. **Creating the server does
not restore its files.**

1. Choose a Spark and ports in the inspected `configuration`. Send the
   [server configuration](/Campfire/api/servers/#configuration-and-lifecycle)
   and `backup_token` together to `POST /servers`. Use the import `token`, not
   the archive ID. Save the new server's `id` from the `201` response.
2. Publish with `POST /servers/{id}/backup-imports/{token}` using that new ID
   and the **same import token**. This requires `server.backups.create` on the
   new server. Save the returned archive `name`, then release the token with
   `DELETE /backup-imports/{token}`.
3. [Restore the backup](/Campfire/api/guide/#restore-a-backup) using that `name`
   and `server.backups.restore`. Wait for success before starting the game.
