#!/bin/sh
set -eu
notice_directory=/runtime/usr/share/licenses/nfm-server
mkdir -p "$notice_directory"
cp "$(go env GOROOT)/LICENSE" "$notice_directory/Go-LICENSE"
CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go list -deps -f '{{with .Module}}{{.Path}}@{{.Version}}|{{.Dir}}{{end}}' ./cmd/nfm-server > /tmp/nfm-modules
sort -u /tmp/nfm-modules > /tmp/nfm-modules-sorted
while IFS='|' read -r module_name module_directory
do
    case "$module_name" in
        *@) continue ;;
        '') continue ;;
    esac
    safe_name=$(printf '%s' "$module_name" | tr '/' '_')
    destination="$notice_directory/$safe_name"
    mkdir -p "$destination"
    for notice in "$module_directory"/LICENSE* "$module_directory"/COPYING* "$module_directory"/NOTICE* "$module_directory"/AUTHORS*
    do
        if [ -f "$notice" ]; then
            cp "$notice" "$destination/"
        fi
    done
done < /tmp/nfm-modules-sorted
