---
title: Plugin development
description: Create a Campfire plugin, define its manifest, build a WebAssembly package and test it before release.
---

Build a copy of [Last backup](/Campfire/plugins/examples/#last-backup) and try it on a test server. The plugin remembers the ID of the last successful backup event. It needs no credentials or network access at runtime. The panel runs it in a sandbox, so you don't need to rebuild Campfire or run a separate service.

## Write a plugin

The [plugins directory](https://github.com/dougmaitelli/Campfire/tree/master/plugins) is a standalone Go module with the [TinyGo SDK](https://github.com/dougmaitelli/Campfire/tree/master/plugins/sdk), a build script and [working examples](/Campfire/plugins/examples/). You only need this directory to build a plugin. Run the commands below from the repository root.

Copy the example to a new directory under `plugins/`:

```sh
cp -R plugins/examples/backup plugins/my-plugin
```

In `plugins/my-plugin/manifest.json`, change `id` from `examples.backup` to a unique ID such as `example.my-plugin`. Change `name` to `My backup tracker` and update `author` and `description`. Leave `main.go` unchanged for the first run.

## Package and manifest

The build script packages two files into a `.campfire-plugin` ZIP:

- `manifest.json` tells Campfire when to run the plugin and what it may do. Keep `events.backups` and `storage` in `permissions`. The `backup.succeeded` rule in `subscriptions` limits the handler to successful backups, excluding failed backups and restores.
- `plugin.wasm` is the WebAssembly module compiled from `main.go`. Its `remember` function reads `event.id` and saves it under `last_backup` in private storage. It doesn't start a backup or read the archive.

The example already sets `schema` and `api_version` to `1`. See the [manifest schema](/Campfire/plugins/manifest/) for other fields and [archive requirements](#archive-requirements) for optional files.

## Build and preview the package

You need a POSIX shell, Docker and Info-ZIP `zip`. Pass the source directory and the output filename to the build script:

```sh
plugins/build.sh plugins/my-plugin .cache/plugins/my-plugin.campfire-plugin
```

The script runs TinyGo 0.45.0 in a container with networking disabled. Only the initial image pull needs network access. To use a local installation of the same compiler instead, prefix the command with `TINYGO=tinygo`. The panel needs neither Docker nor TinyGo to run the package.

On a test panel, sign in as an administrator. Open **Plugins → Install plugin** and select `.cache/plugins/my-plugin.campfire-plugin`. Campfire validates the package and shows a preview without installing it or running the handler. Look for **My backup tracker**, your new ID, version `1.0.0`, the `backup.succeeded` filter, private storage and **No network access**.

## Check the archive offline

Run this command from the repository root with a local Campfire binary:

```sh
campfire check-plugin .cache/plugins/my-plugin.campfire-plugin
```

The checker uses the panel’s archive, manifest and WebAssembly validation without starting the panel, running the handler or contacting any host. It prints `Valid plugin package` on success. On failure it exits nonzero and identifies the first problem without printing your manifest values.

For `manifest.json.update_url`, use an HTTPS URL without credentials or a fragment. For `manifest.json.network.hosts`, declare at least one exact lowercase hostname when requesting `http`, and omit the hosts otherwise. An update URL alone needs no `http` permission. Fix the source, rebuild the archive and check it again.

## Test your plugin

### Try it on a test server

1. Choose **Install plugin** in the preview. The plugin is installed but not yet enabled.
2. In **Settings**, select one test server and choose **Save changes**.
3. In **Permissions**, check that only backup and restore events and private storage are requested. Choose **Enable plugin**, then **Approve and enable**. The subscription is now active.
4. On the test server's **Backups** tab, [create a backup](/Campfire/server-backups/#create-a-backup) and wait for it to succeed.
5. Open **Plugins → My backup tracker → Activity**. Look for `backup.succeeded` with status **Succeeded**. The handler saved the event ID without sending a notification. A failed backup should produce no run.

If there's no run, check that the plugin was enabled and the server assigned before the backup finished. Campfire doesn't replay earlier events.

### Check the packaged handler locally

With the full repository and the Go version in `backend/go.mod`, run this from the repository root. It checks that your copy stores the event ID in `last_backup` and excludes failed backups. The [bundled example tests](/Campfire/plugins/examples/#build-and-test) build their own packages instead.

```sh
CAMPFIRE_BACKUP_PACKAGE="$PWD/.cache/plugins/my-plugin.campfire-plugin" \
  go -C backend test -tags=pluginsdk -count=1 -run '^TestBackupPackage$' ./internal/campfire/plugins/runtime
```

The [test fixture](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/campfire/plugins/runtime/handler_fixture_test.go) validates the ZIP and module with the panel's package parser and runs matching triggers through the real host bindings. Each call to `f.run` starts a fresh WebAssembly instance and returns that attempt's effects and error. Reuse `f` to keep private storage between calls.

Storage reads, storage writes and notifications are off by default, even if the manifest grants them. Set `f.allowGet`, `f.allowPut` or `f.allowNotify` to `true` only for the operations your handler needs. The backup tracker only writes to storage.

To test a change, append this function to [backend/internal/campfire/plugins/runtime/examples_test.go](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/campfire/plugins/runtime/examples_test.go) and replace `TestBackupPackage` with `TestMyPlugin` in the command above. Adapt the trigger and assertions to your handler. Keep the test in the backend, not in the standalone plugin module.

```go
func TestMyPlugin(t *testing.T) {
	f := examplePackage(t, "backup")
	f.allowPut = true
	trigger := &plugins.EventTrigger{Event: serverevents.Event{
		ID: "operation:42", ServerID: "oak", Category: serverevents.BackupEvents, Type: "backup.succeeded",
	}}

	effects, err := f.run(t.Context(), trigger)
	if err != nil || string(f.storage["last_backup"]) != trigger.Event.ID || len(effects.notices) != 0 {
		t.Fatalf("storage %q, notices %v, err %v", f.storage, effects.notices, err)
	}
}
```

HTTP is denied by default, even with the `http` permission. To simulate a response, set `f.reply = fixtureReply{host: "ntfy.sh", status: http.StatusOK}` before the call, using a host from your manifest. The fixture never performs real DNS lookups or opens connections. Use dummy credentials in `f.settings` and check `effects.requests` for the method, URL, headers and body. See `TestDigestPackage` for a scheduled action and `TestTelegramPackage` for a failed POST that must not be retried. Also test missing inputs and values larger than your buffers.

## Adapt the example

Choose [plugin features](/Campfire/plugins/features/) and declare at least one entry point listed in the [manifest schema](/Campfire/plugins/manifest/#schema-1). A sign-in provider can be the only entry point. Campfire rejects modules that import functions without the required permissions. For [browser pages](/Campfire/plugins/features/#plugin-pages), put the finished assets in `ui/`, not the source project for your frontend.

To change the handler, edit `remember` in `main.go`. Keep `package main`, the empty `main` function and the `//export handle` directive directly above `func handle() int32`. Campfire calls only `handle`, not `main` or `_initialize`. Call `sdk.Run` first inside `handle` so it initializes the Go runtime before invoking your function. Return a [handler result](/Campfire/plugins/api/#handler-results-and-retries) to indicate success, failure or a safe retry.

The build targets `wasm-unknown` without WASI or a scheduler. Avoid libraries that require OS services or large amounts of code. For example, `encoding/json` can exceed the [code budget](/Campfire/plugins/api/#runtime-limits). Other languages can target the same [WebAssembly API v1](/Campfire/plugins/api/#webassembly-api-v1).

To [update the test installation](/Campfire/plugins/#update-disable-or-remove):

1. Keep the same `id`, increase `version` in `manifest.json` (for example, to `1.0.1`) and [rebuild the package](#build-and-preview-the-package).
2. Disable the test plugin. Choose **Actions → Update from file**, select the rebuilt file, review the changes and install the update.
3. Check the server assignment, test credentials and destinations. In **Permissions**, [approve and enable the plugin again](/Campfire/plugins/#install-and-approve).

Trigger a new event or [run an action](/Campfire/plugins/#run-an-action) and check the actual result as well as the run status. A successful handler can request a server operation that Campfire later denies. For a page, open it with a user who has the intended access and check any actions it offers.

## Archive requirements

A `.campfire-plugin` is a ZIP with **nonempty regular files**, no encryption, directory entries, duplicate entries or extra files. Both the archive and the total expanded size must fit 16 MiB.

| File            | Requirements                                                                                    |
| --------------- | ----------------------------------------------------------------------------------------------- |
| `manifest.json` | Required; UTF-8 JSON, at most 64 KiB. No duplicate or unknown fields, uppercase keys or `null`. |
| `plugin.wasm`   | Required; the compiled wasm32 module.                                                           |
| `icon.png`      | Optional; at most 1 MiB and 1,024 pixels on either axis.                                        |
| `LICENSE`       | Optional; UTF-8 text, at most 128 KiB.                                                          |
| `ui/…`          | Required for plugin pages only.                                                                 |

The build script packages the optional files if present in the source directory. Never include credentials. The digest identifies the entire archive, not just its executable.

## Prepare a release

Before publishing an update, keep the same plugin ID and increase the manifest version. To check reproducibility, build to two filenames with the same toolchain and compare them with `cmp`. The script strips debug metadata and fixes ZIP entry order, mode and timestamps. Keep your own code free of build dates and absolute paths.

To support [update checks](/Campfire/plugins/#check-for-updates), include a stable [`update_url`](/Campfire/plugins/manifest/#update-url) in each release. Publish the exact tested ZIP at that address. Use a new version even if you only change metadata or bundled pages. Administrators must review and approve each replacement.
