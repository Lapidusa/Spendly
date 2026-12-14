#!/bin/sh
set -eu
cd /tmp
case "$1" in
  proto-lint) exec buf lint /src ;;
  proto|proto-check) ;;
  *) exit 2 ;;
esac
buf generate /src --template /tools/buf.gen.yaml
cd generated
find . -type f -name '*.pb.go' | sort > /tmp/expected
if [ "$1" = proto ]; then
  while IFS= read -r file; do
    mkdir -p "/out/$(dirname "$file")"
    cp "$file" "/out/$file"
  done < /tmp/expected
fi
(cd /out && find . -type f -name '*.pb.go' | sort) > /tmp/actual
diff -u /tmp/expected /tmp/actual
while IFS= read -r file; do
  cmp "$file" "/out/$file"
done < /tmp/expected
