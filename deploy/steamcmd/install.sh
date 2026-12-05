#!/bin/bash
set -euo pipefail
[[ ( $# == 1 || $# == 2 ) && $1 =~ ^[1-9][0-9]{0,9}$ && $1 -le 4294967295 ]] || { echo 'Expected a dedicated server App ID' >&2; exit 2; }
platform_args=()
case "${2-linux}" in
    linux) ;;
    windows) platform_args=(+@sSteamCmdForcePlatformType windows) ;;
    *) echo 'Expected depot platform linux or windows' >&2; exit 2 ;;
esac
cd /opt/steamcmd
# SteamCMD and its self-updates live in the disposable container. The app's
# steamapps manifest and depots belong to the persistent installation.
./steamcmd.sh "${platform_args[@]}" +force_install_dir /mnt/server +login anonymous +app_info_update 1 +app_info_print "$1" +app_update "$1" +quit | tee /tmp/steamcmd.log
# Some bootstrap and login failures do not propagate a failing exit status.
grep -Eq "Success! App '$1' (fully installed|already up to date)" /tmp/steamcmd.log || { echo "SteamCMD did not confirm installation of app $1" >&2; exit 1; }
test -s "/mnt/server/steamapps/appmanifest_$1.acf" || { echo "Missing installed app manifest for $1" >&2; exit 1; }
