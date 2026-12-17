#!/bin/sh
# Publishes the npm packages that `go run ./packaging/npm` made: each system's program
# first, then `hitokoma`, which asks for them. A version npm already has is left alone, so a
# run that stopped partway can be run again. A test version, such as 0.4.1-rc.1, gets the tag
# "next", which nobody installs without asking for it.
#
#   scripts/npm-publish.sh [folder, build/npm unless given] [npm publish's own flags]
set -eu
made=$(cd "${1:-build/npm}" && pwd)
[ $# -eq 0 ] || shift
for folder in "$made"/*-* "$made"/hitokoma; do
	name=$(node -p 'require(process.argv[1]).name' "$folder/package.json")
	version=$(node -p 'require(process.argv[1]).version' "$folder/package.json")
	if [ "$(npm view "$name@$version" version 2>/dev/null)" = "$version" ]; then
		echo "npm has $name $version already"
		continue
	fi
	case $version in
	*-*) tag=next ;;
	*) tag=latest ;;
	esac
	npm publish "$folder" --access public --tag "$tag" "$@"
done
