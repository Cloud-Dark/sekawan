#!/usr/bin/env sh
# Copy the Sekawan skills into a skills directory so they can be used as
# slash commands (for example /sekawan-summarize).
#
# Usage: sh scripts/install-skills.sh [target-dir]
# Default target: $HOME/.claude/skills (Claude Code user skills).
set -eu

repo_dir=$(cd "$(dirname "$0")/.." && pwd)
target=${1:-"$HOME/.claude/skills"}

mkdir -p "$target"
count=0
for dir in "$repo_dir"/skills/*/; do
	name=$(basename "$dir")
	[ -f "$dir/SKILL.md" ] || continue
	mkdir -p "$target/$name"
	cp "$dir/SKILL.md" "$target/$name/SKILL.md"
	echo "installed $name -> $target/$name"
	count=$((count + 1))
done
echo "$count skills installed in $target"
