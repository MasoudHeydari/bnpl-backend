#!/bin/sh
# Prepare Tempo filesystem storage dirs then exec the upstream binary.
set -eu

mkdir -p \
	/var/tempo/wal \
	/var/tempo/blocks

exec /usr/bin/tempo \
	-config.file=/etc/tempo/config.yaml \
	"$@"
