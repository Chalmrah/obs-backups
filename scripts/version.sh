#!/bin/sh
# Prints the build version, derived from git tags.
#
# On a commit tagged vX.Y.Z this prints the tag. Anywhere else it bumps the
# patch number of the nearest tag and appends the commits since it, so three
# commits past v1.2.3 prints v1.2.4-dev.3. With no tag at all the base is
# v0.0.0. Pre-release tags (v1.3.0-rc1) are ignored. A dirty working tree adds
# +dirty.
#
# Needs full history: a shallow clone has no tags to describe.
set -eu

tag=$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude '*-*' 2>/dev/null || true)
if [ -n "$tag" ]; then
	count=$(git rev-list --count "$tag..HEAD")
else
	tag=v0.0.0
	count=$(git rev-list --count HEAD)
fi

dirty=
git diff --quiet HEAD -- 2>/dev/null || dirty=+dirty

if [ "$count" -eq 0 ]; then
	echo "$tag$dirty"
	exit 0
fi

core=${tag#v}
core=${core%%[-+]*}
major=${core%%.*}
rest=${core#*.}
minor=${rest%%.*}
patch=${rest#*.}
echo "v$major.$minor.$((patch + 1))-dev.$count$dirty"
