#!/bin/sh
# Starts the bundle's Hitokoma for this machine, on macOS and Linux. Claude Desktop runs
# this file with /bin/sh because it may unpack a bundle's files without the execute bit
# (modelcontextprotocol/mcpb#294): this gives the bit back, then runs the program in this
# script's place, with the arguments the bundle gave.
set -eu
here=$(dirname "$0")
case "$(uname -s)" in
Darwin)
	os=darwin
	# Apple silicon, even when this shell runs under Rosetta.
	if [ "$(sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ]; then arch=arm64; else arch=amd64; fi
	;;
Linux)
	os=linux
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*)
		echo "This bundle has no Hitokoma for $(uname -m). Install it with install.sh: https://github.com/hitokoma-dev/Hitokoma#quick-start" >&2
		exit 1
		;;
	esac
	;;
*)
	echo "This bundle has no Hitokoma for $(uname -s). Install it from https://github.com/hitokoma-dev/Hitokoma#quick-start" >&2
	exit 1
	;;
esac
program="$here/$os/$arch/hitokoma"
[ -x "$program" ] || chmod u+x "$program"
exec "$program" "$@"
