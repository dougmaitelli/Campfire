#!/bin/sh
# Only the buildinfo fields are shared. Each caller selects its own link mode.
set -eu

# Go splits -ldflags on whitespace; metadata must not introduce more flags.
case "$VERSION$COMMIT$BUILD_DATE" in
  *[[:space:]]*) echo 'Build metadata must not contain whitespace' >&2; exit 1 ;;
esac

pkg=campfire/internal/shared/buildinfo
printf '%s\n' "-X $pkg.Version=$VERSION -X $pkg.Commit=$COMMIT -X $pkg.Date=$BUILD_DATE"
