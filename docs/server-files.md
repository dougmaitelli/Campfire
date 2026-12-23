---
title: Game files
---

Open a server's **Files** tab to browse its game directory. You can view and edit
text files, create files and folders, rename entries, remove folders and their
contents, change permissions, and upload or download files. This view does not expose host files or
Spark's private metadata.

Browsing and downloading require `server.files.read`. Editing, uploads, moving,
archives, and chmod require `server.files.write`; deletion requires
`server.files.delete`. See the [permission hierarchy](/Campfire/authentication/permissions/#permission-hierarchy)
for prerequisite grants.

Browsing, downloads, and file changes work while a game is running, starting,
stopping, or restarting, including a force-stop. Stopping the game before changing
files is recommended to avoid conflicts with the game's own writes. Installation,
updates, reinstalls, backups/restores, deletion, and transfers can still restrict
file access. Text edits check the file revision: reload a changed file before
saving again.

## Paths and the server data root

In **Files**, `/` means **Server data**. This is the server's
persistent data directory, mounted at the Ember's working directory (for example,
`/home/container` or `/data`). It is separate from the container image's system
root and the Spark host filesystem.

Paths always start at this data root. For example, `/config/fabric/` is a folder
and `/config/fabric/settings.json` is a file. A move destination has the same
meaning regardless of which folder you are viewing.

## Find a file

In **Files**, use search or press **Ctrl+F** (**Cmd+F** on macOS) to find files
in the current folder and its subfolders. Press **Escape** to close search.
By default, Campfire
matches part of a filename without reading file contents. To find text instead,
choose **Search file contents** and enter a literal phrase. Both modes ignore case.
Content results show the first matching line number and a short excerpt per file.
Content search considers UTF-8 text files up to **1 MiB** each and reads at most
**8 MiB** per search. As in the text editor, files with invalid UTF-8 or NUL bytes are
skipped. Control characters in a log don't hide matches; previews replace non-tab
control characters with a replacement character. If a file is too large, unreadable,
or a scan limit is reached, the results are marked incomplete.
Choose a match to go to its folder without opening, downloading, or selecting
the file for bulk actions. Paths are relative to the folder you searched.
Search requires the same read access as browsing and skips symbolic links,
special files, and internal staging paths.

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

Select files and folders individually or all at once in the open folder.
Special entries cannot be selected.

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
carries just that item. Review the destination and confirm **Move** before
anything changes. Moving to the current folder, into a selected folder, or into one
of its descendants is not allowed. A conflicting destination name stops the move;
existing items are never overwritten or silently merged.

Moves run one item at a time. If a move fails, further items are not attempted,
confirmed moves remain at their destination, and the error reports how many were
confirmed. There is no rollback. If a result cannot be confirmed, check both
folders before retrying. After refresh, remaining selected items stay selected;
changing folders clears the selection. You cannot cancel a move once it starts.

To duplicate a file or folder, choose **Copy** and enter a destination path
including the new name. A relative path starts in the current folder and `/`
starts at the game-data root. The parent folder must exist. Copy includes
folder contents and never merges or overwrites existing entries. The destination
appears only after the copy finishes; a failed or interrupted copy does not
publish partial files.

## Uploads

Choose **Upload Files** or drag files from your computer into **Files**.
Uploads always go to the **open folder**, even if you drop files onto a
subfolder. You cannot upload folders by dragging them.

The default upload limit is 1024 MiB per file. Operators can change it with
`CAMPFIRE_MAX_UPLOAD_MIB` on the panel. The text editor has a separate 1 MiB limit.

When a filename already exists, or repeats an earlier name in the upload batch,
choose **Skip**, **Overwrite**, or **Rename**. Overwrite is available only for regular
files, never directories or special entries. You can apply an action to remaining
conflicts; automatic renames use unique suggested names. Renaming cannot target
another existing or queued filename. If the destination changes after it was
checked, the upload fails rather than replacing the changed file.

Closing the conflict dialog cancels the remaining queue. **Cancel upload** stops
the current file and remaining queue; completed uploads are kept. **Upload results**
reports completed, explicitly skipped, failed, and not-uploaded files, with per-file
details including replacements and renames. A failed conflict check never falls
back to a blind overwrite. If the final response is lost, see
[unconfirmed results](#progress-and-unconfirmed-results).

## Rename or delete items

A file or folder's **Rename** and **Delete** actions affect only that item,
even when other items are selected. To delete multiple items, use **Delete**
for the selection. Check the names before confirming.

Deleting a folder also deletes its contents. Spark stops at nested mounts,
including bind mounts. If deletion stops partway through a folder, entries
already removed are not restored. If a file is replaced by a folder before
confirmation, Spark refuses to delete it. This protection requires a Spark
with typed-delete support; the browser never falls back to an unguarded delete.

## Folder sizes

Spark returns cached folder sizes and refreshes missing or stale measurements
while you browse. Regular file sizes come from the directory listing. Only
file-read permission is needed.

Spark keeps up to 16 bounded folder scans in memory. Viewers of the same folder share a scan, and opening a measured subfolder can reuse it. Panel and SFTP file changes invalidate overlapping measurements. Changes made directly by the game are picked up when the one-minute cache expires and the folder is being browsed. There are no filesystem watchers or idle background scans. If a refresh fails, the previous totals remain visible with a last-known notice. Maintenance takes priority over these background measurements.

Folder totals sum logical file lengths, not allocated blocks or space freed by deletion. Hard-linked filenames count separately. Spark reads metadata only and skips links, special files, nested mounts, and private staging paths. Each scan is limited to 4,096 entries, 128 KiB of relative names, 64 folder levels and a three-second time budget. A partial scan shows known lower bounds (`≥`) or a dash for unknown sizes, not zero.

## File checksums

Choose **Checksum** for a file to calculate its SHA-256 on Spark. Copy the
hexadecimal digest or paste an expected SHA-256 to compare it in your browser.
A match verifies the bytes against that reference, not whether the file is safe.
This requires only `server.files.read`; no file contents are downloaded, no
hashes are stored, and folders are not scanned. Each calculation is limited to
100 GiB and a 25-second processing budget. If the file changes or is replaced
during the read, retry after writes have finished.

## Archives

Open a supported archive by name to inspect its folders and file sizes without
extracting, downloading, or opening individual files. **Download** and **Extract**
are separate actions. Browsing requires `server.files.read` and a
Spark with archive browsing support; it does not access the backup library.

### Extract an archive

Choose the destination before you start. Both options allow up to **100 GiB**
of expanded data, subject to the server's disk allocation.

- **New folder:** up to **100,000 entries**, with one overall result. If the
  folder appears before extraction starts, Campfire stops rather than merging.
- **Existing folder:** up to **1,000 expanded entries**, including parent
  directories created for nested files. You get per-entry results and can
  resolve conflicts. Existing folders keep their permissions and unrelated files.

**There is no rollback.** Spark writes directly to the destination without a
final review step. Cancellation, a bad checksum, an unsafe or duplicate path,
or a limit can leave completed files and a partially written file. Stop the
game first if it might write to the same files. Back up anything you might
need to restore.

1. Choose **Extract** on the archive. Enter a new or existing folder name, or
   `.` or `./` for the current folder, and confirm.
2. For each file conflict, choose **Skip**, **Overwrite**, or **Rename**.
   A file cannot replace a folder or vice versa. In that case, skip or rename
   the entry. Your choice for a folder applies to its contents too.
3. Check the result in **Files**. If extraction stopped early, the results
   cover only entries encountered so far.

Unrelated entries continue while you decide. You can apply a choice to all
remaining conflicts only when other conflicts are already known. If a file
changes before Spark overwrites it, review the conflict again. Spark will not
overwrite the source archive, even through a hard link.

A conflict expires after **15 minutes** without an accepted response. Checking
progress does not extend the wait. The deadline does not apply while Spark is
decoding or copying files. Expiry stops unresolved work.

Allow space on the Spark host's temporary filesystem as well as the game-data
filesystem. Spark buffers only entries awaiting decisions and their blocked
descendants outside game data. It removes temporary files on completion,
cancellation, expiry, or graceful shutdown. After a crash, the host's
temporary-file cleanup policy applies.

Spark assigns new entries to the server's runtime user with private, writable
permissions: `0600` for files and `0700` for directories and executables.
Group, other, and special permission bits are discarded. Some ZIP archives
do not record executable permissions.

Campfire prevents transfers and operations that require exclusive file access
from overlapping extraction. You can still check or cancel an extraction if a
transfer is queued, but must resolve the transfer before starting extraction
or answering conflicts. Cancellation releases the files only after active
writers stop. See [disk quotas and host storage](/Campfire/spark-agent/#disk-quotas-and-host-storage).

### Create an archive

Use **Archive** to create one archive from the selected items. Choose the format
with the archive name: `.tar.gz` (or `.tgz`) for gzip-compressed tar, or `.zip` for
ZIP. To archive just one folder without changing your selection, use that
folder's **Archive** action. Creating an archive never replaces existing files.
Compression has a 30-minute limit.

### Progress and unconfirmed results

Compression and extraction show byte counts and a percentage when the total
is known. **100% does not mean the operation succeeded.** Wait for confirmation,
including when you cancel. Measurements that do not change for 30 seconds while
you view them are marked stale.

After a disconnect, Campfire checks the original extraction rather than starting
another. Only the initiating account or token can manage it, and current
permissions still apply. Neither compression nor extraction resumes after a
Spark restart.

For uploads, compression, or extraction, **unconfirmed** means Campfire could
not verify the outcome. Check the destination before retrying. Even if all
listed entries succeeded, extraction may not have finished or stopped. You can
review upload and extraction results in **Files** after dismissing a message.

### Supported formats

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

ZIP browsing reads the central directory, not file payloads (so it does **not**
verify file checksums). Tar and RAR are sequential: Spark scans them without
writing files, with a 64 MiB limit on both input and expanded data. Listings are
limited to 1,000 items including implied folders, 128 KiB of path names, and a
four-second scan target. ZIP directories are limited to 2 MiB of metadata. Unsafe,
ambiguous, unsupported, or oversized archives fail without returning a partial listing.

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
changes are not rolled back. If a multi-item change stops, check which item
failed and how many were not started. Retrying skips confirmed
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

**SFTP can delete nonempty folders recursively.** Both `Remove` and `Rmdir`
delete whatever is at the path without checking whether you meant a file or
a folder. Even a file deletion can remove a folder and all its contents if the
path changes. Use [Delete in the browser](#rename-or-delete-items) for the
file-versus-folder check.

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
