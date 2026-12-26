#!/usr/bin/env bash
# Sestaví do dist/ program pro Linux a Windows, balíček pro Claude Desktop a zip pro Windows.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p dist
export CGO_ENABLED=0
version=$(python3 -c 'import json; print(json.load(open("mcpb/manifest.json"))["version"])')
flags=(-trimpath -ldflags "-s -w -X main.version=$version")
GOOS=linux GOARCH=amd64 go build "${flags[@]}" -o dist/hikconv . &
linux=$!
GOOS=windows GOARCH=amd64 go build "${flags[@]}" -o dist/hikconv.exe .
wait "$linux"

# Licence Go a knihoven, které jsou v programu zabudované, se musí šířit s ním.
{
  goroot=$(go env GOROOT)
  for file in "$goroot/LICENSE" /usr/share/licenses/go/LICENSE; do
    [[ -f $file ]] && break
  done
  printf '===== Go (https://go.dev) =====\n\n'
  cat "$file"
  for os in linux windows; do
    GOOS=$os go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' .
  done | sort -u | while read -r path ver dir; do
    printf '\n===== %s %s =====\n\n' "$path" "$ver"
    cat "$dir"/LICENSE*
    for notice in "$dir"/NOTICE*; do
      if [[ -f $notice ]]; then cat "$notice"; fi
    done
  done
} >dist/THIRD_PARTY_NOTICES.txt

python3 - <<'PY'
import json, os, zipfile
m = json.load(open("mcpb/manifest.json"))
entry = m["server"]["entry_point"]
tmp = "dist/hikconv.mcpb.tmp"
with zipfile.ZipFile(tmp, "w", zipfile.ZIP_DEFLATED) as z:
    z.write("mcpb/manifest.json", "manifest.json")
    z.write("dist/hikconv.exe", entry)
    z.write("LICENSE")
    z.write("dist/THIRD_PARTY_NOTICES.txt", "THIRD_PARTY_NOTICES.txt")
os.replace(tmp, "dist/hikconv.mcpb")
tmp = "dist/hikconv-windows.zip.tmp"
with zipfile.ZipFile(tmp, "w", zipfile.ZIP_DEFLATED) as z:
    for name in ("dist/hikconv.exe", "dist/hikconv.mcpb", "dist/THIRD_PARTY_NOTICES.txt"):
        z.write(name, "hikconv/" + os.path.basename(name))
    docs = ["docs/" + name for name in sorted(os.listdir("docs"))]
    for name in ["install.ps1", "LICENSE", "README.md", "README.cs.md", "SECURITY.md", *docs]:
        z.write(name, "hikconv/" + name)
os.replace(tmp, "dist/hikconv-windows.zip")
PY
ls -l dist
