#!/usr/bin/env bash
set -euo pipefail

git diff --numstat --find-renames --no-ext-diff --no-textconv \
  --merge-base "${1:-origin/main}" -- |
  awk -F '\t' -v max_lines=300 -v max_files=8 '
    $1 != "-" { added += $1; deleted += $2 }
    END {
      lines = added + deleted
      printf "PR size: %d/%d lines (+%d -%d), %d/%d files\n",
             lines, max_lines, added, deleted, NR, max_files
      if (lines > max_lines || NR > max_files) {
        print "PR too large. Split it into independently testable changes."
        exit 1
      }
    }
  '
