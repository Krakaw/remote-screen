#!/bin/sh
# The Mac host includes the Windows and Linux builds for LAN downloads.
exec "$(dirname "$0")/../scripts/build.sh"
