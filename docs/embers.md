---
title: Embers
description: Create, import, and update game definitions in the panel.
---

An Ember defines how a game is installed, configured, started, monitored, and
backed up. Multiple servers can share a definition while keeping separate values,
resources, ports, and game data. Administrators manage definitions in **Embers**.
Other server creators can [use an existing Ember](/Campfire/first-server/#2-create-the-server).
For the native format, examples, and validation rules, see the
[Ember schema reference](/Campfire/ember-schema/).

## Create or edit an Ember

Choose **Create Ember** or open an existing definition. You can switch between
the visual editor and **JSON / YAML** without losing your edits. Campfire
converts supported inputs to the current format for review. Loading a definition
does not change the stored version.
Older definitions with declared ports adopt the first as primary during
normalization; current definitions retain an intentional **No primary port**
choice. Review the selection before saving and synchronizing servers.

In **Ports**, optionally designate one **Primary game port**. If its number and protocol are mapped, it supplies `SERVER_PORT` and its host mapping supplies the inherited player connection port. Otherwise, `SERVER_PORT` uses the first mapped container port without inferring a public address. With no mappings it uses the primary, then the first declared port, and is empty if neither exists.

## Browse the official catalog

Use **Embers → Browse official catalog** to find games you haven’t imported.
Select a game and choose **Review definition**. Campfire reads the selected
definition from the [official repository](https://github.com/dougmaitelli/campfire-embers)
at the commit used to list the catalog. Importing saves the version you reviewed,
even if `main` has changed since then.

Campfire tracks the corresponding file on `main` for normal Ember update checks. Browsing does not install game files, replace an Ember, or change a server. If GitHub is unavailable or rate-limits the listing, existing local definitions remain usable.

## Import a definition

| Source       | Supported versions              |
| ------------ | ------------------------------- |
| Native Ember | Schema `1`, `2`                 |
| Pterodactyl  | `PTDL_v1`, `PTDL_v2`            |
| Pelican      | `PLCN_v1`, `PLCN_v2`, `PLCN_v3` |

1. Open **Embers → Import Ember** and upload, paste, or enter a public HTTPS URL.
2. Review the image, installer, variables, and compatibility notes.
3. For an Egg, check the [startup mode](/Campfire/ember-schema/#placeholders)
   in the visual editor’s **Runtime** step:
   - **Use image launcher** (default for new Egg imports) if the image reads
     `STARTUP`. Spark passes the Egg command there and preserves the image’s
     default command, including boot-time setup such as SteamCMD updates.
   - **Run startup command directly** if the image needs Spark to run the game
     command. Select a shell available in the image.
4. Resolve blocking errors and acknowledge warnings, then choose **Import Ember**.
5. [Create a server](/Campfire/first-server/#2-create-the-server) and test
   installation and startup before relying on it for a live game. If the Ember
   offers named startup commands, select one in the server's **General** step.

Import saves a definition; it does not download images, install a game, start it,
or accept an EULA. Use a self-contained export: inherited configuration or installer
scripts are unsupported. Unknown or missing format versions prevent import.
Empty Egg lists exported as `[]`, `{}`, or `null` are accepted.

## Conversion behavior

Startup mode does not change the installer. An Egg installation script that
runs SteamCMD remains a custom script. Only [managed SteamCMD](/Campfire/ember-schema/#installer)
provides Campfire’s public-build checks and [Update game files](/Campfire/servers/#update-game-files).
Review any other setup the script performs before replacing it.

Native Embers and saved imports without `startup_mode` keep direct execution.
If you switch to the image launcher, remove any manual launcher wrapper and
restore the original game command before restarting to avoid running the
launcher twice.

- Egg boolean variables retain their `"1"`/`"0"` values.
- Plain `url` validation is preserved. Protocol-qualified rules such as
  `url:http,https` are unsupported rather than silently discarded.
- `eula`, `java_version`, `pid_limit`, and `steam_disk_space` features add predefined
  actionable error rules. Runtime selection and EULA acceptance remain explicit
  user actions. Alert rules require Spark log-alert support.
- Eggs can include the [`savedata_paths` extension](/Campfire/ember-schema/#declaring-save-data);
  Campfire does not infer save paths from variables or scripts.
- Game backup variables configure the game's own behavior, not Campfire backup
  schedules, storage, or retention.

### Warnings and blocking errors

Warnings identify behavior to review, such as ports or panel-specific features.
Neither a warning acknowledgement nor successful conversion guarantees the image
or installer will work.

Blocking errors indicate behavior Campfire cannot preserve: examples include
inherited definitions, external mounts, privileged installers, custom log-file
tailing, file denylists, unsupported parsers, unknown placeholders, and unsupported
validation rules or regexes. Obtain a compatible export or adapt the definition;
do not simply discard restrictions without understanding their purpose.

## Definition updates

Campfire checks definitions with a public update source once a day. Failed checks
are due for retry after 10 minutes. To retry immediately, select **Embers → Check updates**.
Review and accept changes before replacing the local definition. Historical Ember
versions are not retained.

Updating the definition does not overwrite saved server values. Backup paths
use the latest declaration immediately. For each affected server, check
[whether to review values, sync the deployment, or restart](/Campfire/servers/#apply-an-ember-update).
