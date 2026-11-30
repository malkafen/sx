#!/bin/sh
# Fails if tracked files or commit metadata contain personal data.
# Docs and tests must use placeholders: 192.0.2.x / 198.51.100.x / 203.0.113.x / 10.x,
# example.com, user names like user, deploy, keyuser.
set -u
fail=0

# check <what> <pattern> [allowed pattern]
check() {
  out=$(git grep -nIE "$2" -- . ':!scripts/check-private.sh' ':!go.sum' | grep -vE "${3:-^$}")
  if [ -n "$out" ]; then
    echo "private data ($1):"; echo "$out"; fail=1
  fi
}

check "private LAN address, use 192.0.2.x or 10.x" \
  '192\.168\.[0-9]+\.[0-9]+|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]+\.[0-9]+'
check "e-mail address" \
  '[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.(com|net|org|io|ru|dev|me|local|internal)\b' \
  '@(example\.(com|net|org)|users\.noreply\.github\.com|github\.com)\b'
check "home directory" '(/home|/Users)/[a-z][a-z0-9_-]*' '/home/(keyuser|pwuser|tester|user)\b'
check "token or private key" \
  'gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|BEGIN [A-Z ]*PRIVATE KEY'
check "internal host name" '\.(private|corp|intra)\.[a-z]+'

emails=$(git log --format='%ae%n%ce' | sort -u | grep -vE '@users\.noreply\.github\.com$|^noreply@github\.com$')
if [ -n "$emails" ]; then
  echo "private data (commit e-mail, use the GitHub noreply address):"; echo "$emails"; fail=1
fi

[ $fail = 0 ] && echo "no private data found"
exit $fail
