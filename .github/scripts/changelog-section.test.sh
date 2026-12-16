#!/bin/sh
# Self-test of changelog-section.sh. Run: sh .github/scripts/changelog-section.test.sh
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
script="$here/changelog-section.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

cat > "$tmp/CHANGELOG.md" <<'MD'
# Changelog

## [Unreleased]

- Not yet.

## [1.1.0] - 2027-01-10

### Fixed

- Something in 1.1.0.

## [1.0.0] - 2026-12-20

### Added

- First release.

## [1.0.0-rc.1] - 2026-12-18

- Candidate.

## [0.9.0] - 2026-11-01

[1.1.0]: https://example.org/compare/v1.0.0...v1.1.0
[1.0.0]: https://example.org/releases/v1.0.0
MD

fail=0
check() {
	name=$1 want=$2 got=$3
	if [ "$got" != "$want" ]; then
		printf 'FAIL %s\n--- want\n%s\n--- got\n%s\n' "$name" "$want" "$got"
		fail=1
	else
		echo "ok   $name"
	fi
}

check "middle section" "$(printf '### Added\n\n- First release.')" "$(sh "$script" 1.0.0 "$tmp/CHANGELOG.md")"
check "first section" "$(printf '### Fixed\n\n- Something in 1.1.0.')" "$(sh "$script" 1.1.0 "$tmp/CHANGELOG.md")"
check "pre-release, not confused with 1.0.0" "- Candidate." "$(sh "$script" 1.0.0-rc.1 "$tmp/CHANGELOG.md")"

# CRLF input gives LF output.
sed 's/$/\r/' "$tmp/CHANGELOG.md" > "$tmp/crlf.md"
check "CRLF file" "$(printf '### Added\n\n- First release.')" "$(sh "$script" 1.0.0 "$tmp/crlf.md")"

for bad in 2.0.0 1.0 0.9.0; do
	if sh "$script" "$bad" "$tmp/CHANGELOG.md" >/dev/null 2>&1; then
		echo "FAIL $bad must be refused (missing or empty section)"
		fail=1
	else
		echo "ok   refuses $bad"
	fi
done
if sh "$script" 1.0.0 "$tmp/nope.md" >/dev/null 2>&1; then echo "FAIL missing file accepted"; fail=1; else echo "ok   refuses a missing file"; fi

exit "$fail"
