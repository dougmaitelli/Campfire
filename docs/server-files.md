---
title: Game files
---

Open a server's **Files** tab to browse its game directory. You can view and edit
text files, create files and folders, rename entries, remove folders and their
contents, change permissions, and upload or download files. This view does not expose host files or
Spark's private metadata.

Browsing and downloading require `server.files.read`. Editing, uploads, moving,
archives, and chmod require `server.files.write`; deletion requires
`server.files.delete`. See the [permission hierarchy](/Campfire/authentication/#permission-hierarchy)
for prerequisite grants.

Browsing, downloads, and file changes work while a game is running, starting,
stopping, or restarting, including a force-stop. Stopping the game before changing
files is recommended to avoid conflicts with the game's own writes. Installation,
updates, reinstalls, backups/restores, deletion, and transfers can still restrict
file access. Text edits check the file revision: reload a changed file before
saving again.

## Paths and the server data root

The **Server data** breadcrumb is `/` in the file manager. This is the server's
persistent data directory, mounted at the Ember's working directory (for example,
`/home/container` or `/data`). It is separate from the container image's system
root and the Spark host filesystem.

Paths always start at this data root. For example, `/config/fabric/` is a folder
and `/config/fabric/settings.json` is a file. A move destination has the same
meaning regardless of which folder you are viewing.

## Find a file

Press **Ctrl+F** (**Cmd+F** on macOS) in the file browser, or choose the search
icon at the right of the folder breadcrumbs. The search overlay finds filenames
in the current folder and its subfolders. Press **Escape** to close it.
By default, enter part of a filename; this never reads file contents. To find text instead,
select **Search file contents** and enter a literal phrase. Both modes ignore case.
Content results show the first matching line number and a short excerpt per file.
Content search considers UTF-8 text files up to **1 MiB** each and reads at most
**8 MiB** per search. As in the text editor, files with invalid UTF-8 or NUL bytes are
skipped. Control characters in a log don't hide matches; previews replace non-tab
control characters with a replacement character. If a file is too large, unreadable,
or a scan limit is reached, the results are marked incomplete.
Choose a match to go to its folder and highlight the file. This does not open,
download, or check the file for bulk actions. Use the normal row actions to
choose what to do next. Result paths are relative to the folder you searched. Search uses the same read access
as browsing, and skips symbolic links, special files, and internal staging paths.

Search and the file browser share a maximum folder depth of **64 from the server
data root**. Starting a search in a subfolder does not reset this limit. Files
in the last allowed folder are still visible; deeper folders are not shown.

A browser listing shows at most **1,000 entries**. In a wider folder it shows a
partial listing that includes the file you chose from search, even if it falls
outside the first 1,000 entries. Search itself returns at most 100 matches and
scans up to 10,000 entries with a two-second target. Content reads check the
deadline between chunks; a filesystem call already in progress can take longer. Notices distinguish partial
listings and incomplete search results from complete ones.

## Selecting and moving items

Use the checkboxes to select files and folders. The header checkbox selects or
clears all selectable items in the open folder; **Clear selection** clears the
current selection. Special entries cannot be selected.

- Click row space to select one item. **Shift-click** selects a range in the
  displayed order; **Ctrl-click** (or **Cmd-click** on macOS) adds or removes an
  item. Checkboxes are additive, and Shift-clicking a checkbox can select or clear
  a range. Ordinary clicks on filenames still open them.
- With a row focused, use **Up/Down**, **Home/End**, or type a name prefix to select
  an item. **Shift** extends a range; **Ctrl/Cmd** with navigation keys moves focus
  without changing the selection. **Space** toggles the focused item,
  **Ctrl/Cmd+A** selects all, **Escape** clears, and **Enter** opens the item.
  These shortcuts do not take over text fields or other controls.
- With a mouse, drag across unselected row space to draw a selection rectangle.
  Hold **Ctrl/Cmd** or **Shift** to add to the current selection. Drag near the
  scroll area's top or bottom edge to continue through a long listing. **Escape**
  cancels the rectangle and restores the starting selection. Touch scrolling
  remains unchanged; use checkboxes on touch devices.

Choose **Move**, or drag a filename or selected row onto a folder or breadcrumb.
Dragging a selected item carries the selected group; dragging an unselected item
carries just that item. Dropping opens **Move selected items** with the destination
filled in: review it, then choose **Move** to proceed, or **Cancel** to leave files
where they are. Moving to the current folder, into a selected folder, or into one
of its descendants is not allowed. A conflicting destination name stops the move;
existing items are never overwritten or silently merged.

Moves run one item at a time. If a move fails, further items are not attempted,
confirmed moves remain at their destination, and the error reports how many were
confirmed. There is no rollback. If a result cannot be confirmed, check both
folders before retrying. After refresh, remaining selected items stay selected;
changing folders clears the selection. Once confirmed, a running move cannot be
cancelled from the dialog.

Dragging items already in the listing moves them; dragging files from your
computer uploads them into the open folder. Dropping an OS file onto a folder row
still uploads to the **open folder**, not that row. The **Move** and **Upload Files**
buttons remain available without drag gestures.

## Uploads

The browser displays the configured upload limit. Its default is 1024 MiB per
file; operators can change `CAMPFIRE_MAX_UPLOAD_MIB` on the panel. The text editor
has a separate 1 MiB limit. Uploads show progress and can be cancelled.

Choose **Upload Files** or drag files onto the file browser to upload into the
open folder. Folder drops are unsupported.

When a filename already exists, or repeats an earlier name in the upload batch,
choose **Skip**, **Overwrite**, or **Rename**. Overwrite is available only for regular
files, never directories or special entries. You can apply an action to remaining
conflicts; automatic renames use unique suggested names. Renaming cannot target
another existing or queued filename. If the destination changes after it was
checked, the upload fails rather than replacing the changed file.

Closing the conflict dialog cancels the remaining queue. **Cancel upload** stops
the current file and remaining queue; completed uploads are kept. **Upload results**
reports completed, explicitly skipped, failed, and not-uploaded files, with per-file
details including replacements and renames. If the final commit response is lost,
the result is **unconfirmed**, not assumed to have failed or completed; check the
destination before retrying. A failed conflict check never falls back to a blind
overwrite.

Upload and extraction results remain available in **Files** after a success
message expires or you dismiss an error. Expand the results to check each entry.

Use **⋯ → Rename** on a file or folder to change its name. No selection is required.
The **⋯ → Delete** action applies only to that row, even when other rows are
selected. Confirm the named file or folder before deleting it. Deleting a folder
also deletes its contents. If a file is replaced by a folder before confirmation,
Spark refuses to delete it. This protection requires a Spark with typed-delete
support; the browser does not fall back to an unguarded delete. Use the selection
toolbar to delete multiple items. Spark stops at nested mounts, including bind mounts, rather than deleting their contents. If deletion stops partway through a folder, entries already removed are not restored.

## Folder sizes

Folder totals appear automatically in the **Size** column without changing the listing order. Files opens immediately: Spark returns any cached totals, then refreshes missing or stale measurements while you browse. Regular file sizes always come from the directory listing. Only file-read permission is needed.

Spark keeps up to 16 bounded folder scans in memory. Viewers of the same folder share a scan, and opening a measured subfolder can reuse it. Panel and SFTP file changes invalidate overlapping measurements. Changes made directly by the game are picked up when the one-minute cache expires and the folder is being browsed. There are no filesystem watchers or idle background scans. If a refresh fails, the previous totals remain visible with a last-known notice. Maintenance takes priority over these background measurements.

Folder totals sum logical file lengths, not allocated blocks or space freed by deletion. Hard-linked filenames count separately. Spark reads metadata only and skips links, special files, nested mounts, and private staging paths. Each scan is limited to 4,096 entries, 128 KiB of relative names, 64 folder levels and a three-second time budget. A partial scan shows known lower bounds (`≥`) or a dash for unknown sizes, not zero.

## File checksums

Open the file row’s **⋯** actions menu and choose **Checksum** to calculate its SHA-256 on Spark. Copy the
hexadecimal digest or paste an expected SHA-256 to compare it in your browser.
A match verifies the bytes against that reference, not whether the file is safe.
This requires only `server.files.read`; no file contents are downloaded, no
hashes are stored, and folders are not scanned. Each calculation is limited to
100 GiB and a 25-second processing budget. If the file changes or is replaced
during the read, retry after writes have finished.

## Archives

Click a supported archive’s **filename** to browse its folders and file sizes in a
read-only dialog. No member is extracted, downloaded, or opened. Download and
**Extract** remain separate actions in the file’s **⋯** menu. Browsing requires `server.files.read` and a
Spark with archive browsing support; it does not access the backup library.

ZIP browsing reads the central directory, not file payloads (so it does **not**
verify file checksums). Tar and RAR are sequential: Spark scans them without
writing files, with a 64 MiB limit on both input and expanded data. Listings are
limited to 1,000 items including implied folders, 128 KiB of path names, and a
four-second scan target. ZIP directories are limited to 2 MiB of metadata. Unsafe,
ambiguous, unsupported, or oversized archives fail without returning a partial listing.

Use **Archive** to create one archive from the selected items. Choose the format
with the archive name: `.tar.gz` (or `.tgz`) for gzip-compressed tar, or `.zip` for
ZIP. The toolbar defaults to `archive.tar.gz`. To archive just one folder, choose **Archive** from that folder’s **…** menu. It suggests `<folder>.tar.gz` and leaves the table selection unchanged.

Choose **… → Copy** on an individual file or folder to duplicate it, including folder contents. Enter a destination path including the new name; a relative path starts in the current folder and `/` starts at the game-data root. The parent folder must already exist. Copy never merges or overwrites existing entries. The destination appears only after the copy finishes. A failed or interrupted copy does not publish partial files.

| Format                                        | Extract                                    | Create |
| --------------------------------------------- | ------------------------------------------ | ------ |
| ZIP (`.zip`)                                  | Yes                                        | Yes    |
| Tar + gzip (`.tar.gz`, `.tgz`)                | Yes                                        | Yes    |
| Uncompressed tar (`.tar`)                     | Yes                                        | No     |
| Tar + xz (`.tar.xz`, `.txz`)                  | Yes                                        | No     |
| Tar + lzip (`.tar.lz`, `.tlz`)                | Yes, lzip version 1                        | No     |
| Tar + bzip2 (`.tar.bz2`, `.tbz2`, `.tbz`)     | Yes                                        | No     |
| Tar + lz4 (`.tar.lz4`)                        | Yes                                        | No     |
| Tar + zstd (`.tar.zst`, `.tar.zstd`, `.tzst`) | Yes                                        | No     |
| RAR (`.rar`)                                  | Single-volume, unencrypted RAR 4 and RAR 5 | No     |
| 7z (`.7z`)                                    | No                                         | No     |

Extensions are case-insensitive. Standalone compressed files, split archives,
password-protected archives, and external compression dictionaries are not
supported. XZ, lzip, zstd, and RAR decoder dictionaries/windows are limited to
128 MiB. Files with unsupported compression options or damaged checksums fail
rather than being reported as successfully extracted. Concatenating separate tar
archives is unsupported; later members are not silently ignored.

These formats apply to **Files**, not portable Campfire backup imports. Update
older Sparks before using ZIP creation or the additional tar extraction formats.

Compression and extraction show progress **inside their dialogs**, including
extraction into a new folder. Progress includes labelled byte counts and a
percentage when the total is known. Otherwise the bar is indeterminate.
**100% is not a success message**: wait for confirmation that the operation has
finished. Measurements that remain unchanged for 30 seconds while you view them
are marked stale.

Select one or more items and choose **Archive** to compress them. Existing files
are never replaced by the new archive. You can cancel from the dialog; wait for
Campfire to confirm that it stopped. If the result is **unconfirmed**, check the
destination before trying again. Compression has a 30-minute limit and does not
resume after a Spark restart.

Extract into a new or existing folder. Enter `.` or `./` to use the current
folder. Existing directories merge normally, preserving unrelated contents and
permissions; their existence alone does not trigger a question. There is no
upfront plan or final apply step.

Entries are read once and written directly into the destination. Nonconflicting
entries continue while actual collisions are queued. File conflicts use the same
**Skip / Overwrite / Rename** controls as uploads. Apply-to-all is offered only
when other known conflicts remain. A file cannot replace a directory, or vice
versa: choose Skip or Rename for those collisions. A blocking directory decision
holds its archive subtree, not unrelated entries; skipping or renaming the parent
also skips or relocates that subtree.

Only entries awaiting decisions (including blocked descendants) are buffered in
an OS temporary directory **outside game data**. Extraction creates no private
staging folders or new reserved filename prefixes in the game-data volume. An
approved entry is copied to its destination; it does not require a same-filesystem
rename. Temporary conflict contents are removed on completion, cancellation,
expiry, or graceful Spark shutdown. A process crash loses the operation; leftover
OS temporary data is subject to the host's temporary-file cleanup policy.

A conflict wait expires after **15 minutes** without an accepted response. Status
polling does not extend it. Active decoding/copying is not subject to this human
response deadline. Expiry stops unresolved work and keeps files already written.
An open conflict dialog closes when the server confirms expiry; it does not need
another user decision. Browser cancellation also dismisses any pending prompt.
A browser disconnect does not restart extraction; the UI uses the operation ID to
recover responses, and an unavailable operation is never restarted automatically.
Every request checks current permissions and is bound to its initiating identity
and server. A Spark restart does not resume a partially completed operation.

Overwrite decisions are checked against the observed destination immediately
before writing, after any allocation reconciliation. If it changed, review the
actual conflict again. The source archive is protected from replacement, including
through existing hardlinks. **Stop the game first** when consistent contents matter: these checks are optimistic, not a
filesystem-wide lock against external game writes. Campfire does prevent its own
filesystem-exclusive lifecycle operations and Spark transfers from overlapping an
extraction. Cancellation releases that protection only after active writers stop.
An already-queued transfer does not block extraction status or cancellation;
starting extraction or answering conflicts remains fenced until the transfer is
resolved.
Allocation checks account for extracted/replaced files and periodically reconcile
with game-data usage instead of rescanning the entire tree for every member. Where
available, the Spark filesystem enforces the game-data allocation. See
[disk quotas and host storage](/Campfire/spark-agent/#disk-quotas-and-host-storage).

Extraction is not transactional. Errors, cancellation, bad checksums, duplicate
normalized paths, unsafe later entries, or exhausted limits can leave completed
files **and a partially written current file**. There is no rollback. Duplicate
members stop extraction instead of silently keeping the first or last version.
Results cover entries encountered before stopping; later members may not have
been read. If a response cannot be recovered, unresolved outcomes are
**unconfirmed**; check the destination before trying again. Operation-level
cancellation is kept separately from encountered entry results, so cancelling
before the first entry does not report a finished extraction. If stopping a
running scanner cannot be confirmed, completion is unconfirmed even when all
entries observed so far were written successfully.

Extraction into an existing folder supports at most **1,000 expanded entries**,
including parent directories created for nested files. Extraction into a new
folder supports **100,000 entries** and shows an overall result rather than a
per-file breakdown. Both have a **100 GiB** expansion limit and use the same
Extract dialog with progress and cancellation.

If a folder appears at a new destination before extraction starts, Campfire stops
instead of merging or overwriting its contents. Cancellation or reaching a limit
can leave partial files in either case. If Campfire cannot confirm whether the
operation stopped, the result is **unconfirmed**; check the destination before
retrying.

Update older Sparks if they report that these archive operations are unsupported.
Allow space on both the game-data filesystem and the OS temporary filesystem
when many entries need conflict decisions.

Extraction assigns files and folders to the server's runtime user and replaces
archive permissions for newly created entries with private, writable defaults: `0600` for files and `0700`
for directories. Executable files receive `0700`; group, other, and special
permission bits are discarded. ZIP files created on some platforms do not record
executable permissions.

## Permissions

Select files or folders and choose **Permissions** to apply an octal mode to all
selected items.
For example, use `755` for an executable startup script such as
`start_game_bepinex.sh`, or `644` for a regular configuration file. By default only the selected items change. Select **Include folder contents**
when you want the same mode applied to the files and directories beneath selected
folders. Directories need execute permission for traversal: applying `644` to a
tree can make its directories inaccessible. Spark changes directories after their
contents and skips symbolic links, multiply-linked files, nested mounts, special
files and private staging paths. The server data root cannot be selected.

Recursion requires an updated Spark and Linux `openat2` support. Each selected folder has a limit of 10,000
descendant entries, a maximum directory depth of 64 from the data root, and a
two-second processing budget. An error or limit can leave some items changed;
changes are not rolled back. If a multi-item change stops, the dialog identifies
the item that failed and how many were not started. Retrying skips confirmed
items. Choose smaller subfolders for large trees.

## SFTP

Operators can enable the panel's SFTP gateway with `CAMPFIRE_SFTP_LISTEN` and
publish that TCP port separately from HTTP. Connect to the panel's SFTP address,
use the server ID shown in **Files** as the username, and use a personal API
token as the password. Verify the panel's SSH host-key fingerprint in your client.

Alternatively, add an OpenSSH **public** key under **My profile → Actions → SSH keys**. For key login the SFTP username is `USERNAME+SERVER_ID`, so the gateway knows which account and server to check. For example, `sftp -i ~/.ssh/id_ed25519 -P 2022 alice+game@panel.example.com` connects Alice to server `game` (replace the port and host). No API token is needed: the account’s current server permissions apply. Revoking a key blocks its next file operation, even on open sessions, without interrupting sessions using other keys.

The account (and the token, when using password login) needs `server.files.read` and its prerequisites. Add
`server.files.write` for uploads and file changes, and `server.files.delete` for
deletion. SFTP exposes only that server's game files and checks current access on
each operation. Shell access, forwarding, and in-place editing are unsupported.

**Interrupted uploads:** Reconnect with the same key or token and use your client's
resume command on the **original destination**, with the same unchanged local file.
For up to one hour after the last write, clients that open the file for resume
and query the write handle's size can continue from the staged byte count.
Listings, ordinary size checks, and downloads still see the last published file,
or no file if the upload was new. A successful close replaces the destination only
if it has not changed since the upload began.

Some clients, including OpenSSH `reput`, choose the offset from a path lookup
before opening the file. This works only if the published size matches the
checkpoint. If the client cannot resume, choose **Overwrite** (`put` in OpenSSH)
to explicitly discard the checkpoint and start from zero.

Resume requires a contiguous staged prefix. After a write error, an expired
checkpoint, or a panel or Spark restart, start a fresh upload. For an interrupted
download, use `reget` only if the remote file has not changed since the first
attempt: SFTP does not compare the local partial file with the remote contents.
