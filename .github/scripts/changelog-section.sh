#!/bin/sh
# Print the release notes of one version from a Keep a Changelog file.
#
# Usage: sh .github/scripts/changelog-section.sh X.Y.Z [CHANGELOG.md]
#
# Prints the body of the `## [X.Y.Z]` section (heading excluded) up to the
# next `## ` heading or the link-reference block at the end of the file, with
# leading and trailing blank lines trimmed. Fails, naming the version, when
# the section is missing or empty: a release must never be published with
# notes that silently say nothing.
#
# POSIX sh + awk, so it runs the same on a runner and on a developer machine.

set -eu

version=${1:-}
file=${2:-CHANGELOG.md}

if [ -z "$version" ]; then
	echo "usage: $0 X.Y.Z [CHANGELOG.md]" >&2
	exit 2
fi
if [ ! -f "$file" ]; then
	echo "changelog-section: $file does not exist" >&2
	exit 1
fi

notes=$(awk -v want="$version" '
	{ sub(/\r$/, "") }
	/^## / {
		if (inside) exit
		heading = $0
		sub(/^## +\[/, "", heading)
		if (index(heading, want "]") == 1) { inside = 1; found = 1; next }
	}
	# The link references ("[1.0.0]: https://...") close the last section.
	inside && /^\[[^]]+\]: / { exit }
	inside { print }
	END { if (!found) exit 3 }
' "$file") || {
	rc=$?
	if [ "$rc" -eq 3 ]; then
		echo "changelog-section: $file has no \"## [$version]\" section" >&2
	fi
	exit 1
}

# Trim leading and trailing blank lines.
notes=$(printf '%s\n' "$notes" | awk 'NF { started = 1 } started { lines[++n] = $0 } END { while (n > 0 && lines[n] ~ /^[[:space:]]*$/) n--; for (i = 1; i <= n; i++) print lines[i] }')

if [ -z "$notes" ]; then
	echo "changelog-section: the \"## [$version]\" section of $file is empty" >&2
	exit 1
fi

printf '%s\n' "$notes"
