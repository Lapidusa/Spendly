#!/bin/sh
set -eu
umask 077
# The ACL file contains a hex digest so whitespace, quotes and $ in passwords are literal.
digest=$(printf '%s' "$REDIS_PASSWORD" | sha256sum)
printf 'user default on #%s ~* &* +@all\n' "${digest%% *}" > /tmp/spendly-users.acl
unset REDIS_PASSWORD
exec redis-server --aclfile /tmp/spendly-users.acl --appendonly yes
