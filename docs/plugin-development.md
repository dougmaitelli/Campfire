---
title: Plugin development
description: Create a Campfire plugin, define its manifest, build a WebAssembly package and test it before release.
---

A Campfire plugin is a WebAssembly module and a manifest packaged in a single `.campfire-plugin` file. The panel runs it in a sandbox. You don't need to rebuild Campfire or run a separate service.

This guide uses TinyGo. See [Plugin features](/Campfire/plugins/features/) to choose triggers and permissions, and the [Plugin API](/Campfire/plugins/api/) for SDK functions and browser calls. Other languages can target the same [WebAssembly API v1](/Campfire/plugins/api/#webassembly-api-v1).

## Write a plugin

The [plugins directory](https://github.com/dougmaitelli/Campfire/tree/master/plugins) is a standalone Go module. It includes the [TinyGo SDK](https://github.com/dougmaitelli/Campfire/tree/master/plugins/sdk), a packaging script and [working examples](/Campfire/plugins/examples/). You can copy that directory alone to develop plugins. The commands below run from the repository root.

Start with a copy of [Last backup](/Campfire/plugins/examples/#last-backup). It has just two source files and needs no credentials or network access at runtime.

```sh
cp -R plugins/examples/backup plugins/my-plugin
```

- **`manifest.json`** declares the plugin's identity, triggers and permissions. Change `id` to a unique value such as `example.my-plugin` and update `name`, `author` and `description`.
- **`main.go`** implements the handler. Keep `package main`, the empty `main` function and the `//export handle` directive directly above `func handle() int32`. Edit the function passed to `sdk.Run` to change what the plugin does.
- **`ui/`** is optional. Add it if your plugin supplies [browser pages](/Campfire/plugins/features/#plugin-pages). Put the finished HTML, scripts, styles and assets here, not the source project for your frontend.

Campfire calls only `handle`, not `main` or `_initialize`. Call `sdk.Run` first inside `handle` so it initializes the Go runtime before invoking your function. Return a [handler result](/Campfire/plugins/api/#handler-results-and-retries) to tell Campfire whether the attempt succeeded, failed or can safely be retried.

The build targets `wasm-unknown` without WASI or a scheduler. Avoid libraries that require OS services or large amounts of code. For example, `encoding/json` can exceed the [code budget](/Campfire/plugins/api/#runtime-limits).

## Package and manifest

A `.campfire-plugin` is a ZIP with **nonempty regular files**, no encryption, directory entries, duplicate entries or extra files. Both the archive and the total expanded size must fit 16 MiB.

| File            | Requirements                                                                                    |
| --------------- | ----------------------------------------------------------------------------------------------- |
| `manifest.json` | Required; UTF-8 JSON, at most 64 KiB. No duplicate or unknown fields, uppercase keys or `null`. |
| `plugin.wasm`   | Required; the compiled wasm32 module.                                                           |
| `icon.png`      | Optional; at most 1 MiB and 1,024 pixels on either axis.                                        |
| `LICENSE`       | Optional; UTF-8 text, at most 128 KiB.                                                          |
| `ui/…`          | Required for plugin pages only.                                                                 |

The SDK packages the optional files if present in the source directory. Never include credentials. The digest identifies the entire archive, not just its executable.

Use the [Plugin manifest schema](/Campfire/plugins/manifest/) for a complete `manifest.json`, field types, defaults and validation rules. Set `schema` and `api_version` to `1`, then declare at least one event permission, named action or page. Keep the manifest in sync with the handler: Campfire rejects modules that import functions without the required permissions.

## Build and preview the package

You need a POSIX shell, Docker and Info-ZIP `zip`. Pass the source directory and the output filename to the build script:

```sh
plugins/build.sh plugins/my-plugin .cache/plugins/my-plugin.campfire-plugin
```

The script compiles the Go package into `plugin.wasm` and bundles it with the manifest and any optional files. You don't need to compile the module separately.

The script uses TinyGo 0.45.0 in a container with networking disabled. Only the initial image pull needs network access. To use a local installation of the same compiler instead, prefix the command with `TINYGO=tinygo`. Neither Docker nor TinyGo is needed to run a packaged plugin on the panel.

Have an administrator [preview the package](/Campfire/plugins/#install-and-approve) to validate it against the panel's sandbox. Check the plugin ID, version, permissions and network hosts before approving it. Previewing a package does not run the handler.

## Test your plugin

### Check the packaged handler locally

Test the compiled `plugin.wasm` from the archive you plan to install. The [Telegram tests](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/telegram/telegram.test.mjs) show how to load it in Node.js, supply the `campfire` imports it uses and capture requests without real credentials or network calls.

Use a fresh WebAssembly instance for each attempt. Check the return code and the effects of the handler: what it stores, sends or requests. Include missing inputs and values larger than the handler's buffers. For external writes, check that a failure doesn't cause a duplicate send.

In the full repository, [run the bundled example tests](/Campfire/plugins/examples/#build-and-test) to check the SDK and sandbox together. `make test-plugin-sdk` tests the four bundled examples, not your new directory.

### Try it on a test server

1. Install the previewed package on a test panel, assign a test server and approve only the expected permissions. Use test credentials and destinations. **Enabling a plugin activates its event subscriptions immediately.**
2. Trigger an event or [run an action](/Campfire/plugins/#run-an-action). For the unmodified backup handler, complete a backup and check **Plugins → Activity** for a successful run. A failed backup should not trigger it.
3. Check the actual result as well as the run status. For instance, a successful handler can request a server operation that Campfire later denies. For a page, open it with a user who has the intended access and check any actions it offers.

### Prepare a release

Before publishing an update, keep the same plugin ID and increase the manifest version. To check reproducibility, build to two filenames with the same toolchain and compare them with `cmp`. The script strips debug metadata and fixes ZIP entry order, mode and timestamps. Keep your own code free of build dates and absolute paths.

To support [update checks](/Campfire/plugins/#check-for-updates), include a stable [`update_url`](/Campfire/plugins/manifest/#update-url) in each release. Publish the exact tested ZIP at that address. Use a new version even if you only change metadata or bundled pages. Administrators must review and approve each replacement.
