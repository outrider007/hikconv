#!/usr/bin/env bash
# Nainstaluje nebo aktualizuje hikconv pro přihlášeného uživatele (Linux). Nepotřebuje sudo.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
app=${XDG_DATA_HOME:-$HOME/.local/share}/hikconv
bin=$HOME/.local/bin

# Jazyk se vybírá stejně jako v programu.
language=${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}
case ${HIKCONV_LANG:-} in cs | en) language=$HIKCONV_LANG ;; esac
t() {
  case $language in
    cs | cs[_.]*) printf '%s\n' "$1" ;;
    *) printf '%s\n' "$2" ;;
  esac
}

if [[ $(id -u) == 0 ]]; then
  t "Spusť skript jako běžný uživatel, bez sudo." \
    "Run the script as an ordinary user, without sudo." >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if command -v go >/dev/null && [[ -f $here/go.mod ]]; then
  t "Sestavuji program…" "Building the program…"
  (cd "$here" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$tmp/hikconv" .)
elif [[ -f $here/dist/hikconv ]]; then
  cp "$here/dist/hikconv" "$tmp/hikconv"
else
  t "Chybí Go a není tu ani hotový program dist/hikconv. Nainstaluj Go 1.27 nebo novější." \
    "Go is missing and there is no ready-made dist/hikconv. Install Go 1.27 or newer." >&2
  exit 1
fi

if [[ -e $bin/hikconv && ! -L $bin/hikconv ]]; then
  t "$bin/hikconv už existuje a nevytvořil ho tento skript. Přesuň ho jinam a spusť instalaci znovu." \
    "$bin/hikconv already exists and was not made by this script. Move it away and run the installation again." >&2
  exit 1
fi
mkdir -p "$app" "$bin"
install -m 755 "$tmp/hikconv" "$app/hikconv"
ln -sfn "$app/hikconv" "$bin/hikconv"
t "Nainstalováno: $app/hikconv" \
    "Installed: $app/hikconv"

if [[ -e $app/.env ]]; then
  t "Klíč zůstává beze změny: $app/.env" \
    "The key stays as it is: $app/.env"
elif [[ -t 0 ]]; then
  read -rsp "$(t "Šifrovací klíč z NVR (nezobrazuje se, Enter = doplnit později): " \
    "Encryption key of the NVR (not shown, Enter = fill in later): ")" key
  echo
  if [[ -n $key ]]; then
    (umask 077 && printf 'SIFROVACI_KLIC="%s"\n' "$key" >"$app/.env")
    t "Klíč uložen: $app/.env" \
    "Key saved: $app/.env"
  fi
fi
[[ -e $app/.env ]] || t "Klíč doplníš do souboru $app/.env jako řádek SIFROVACI_KLIC=tvůj klíč" \
    "Put the key into the file $app/.env as the line SIFROVACI_KLIC=your key"

missing=0
for tool in ffmpeg ffprobe; do
  command -v "$tool" >/dev/null || missing=1
done
if [[ $missing == 1 ]]; then
  t "Ještě chybí ffmpeg. Arch: sudo pacman -S ffmpeg, Debian a Ubuntu: sudo apt install ffmpeg" \
    "ffmpeg is still missing. Arch: sudo pacman -S ffmpeg, Debian and Ubuntu: sudo apt install ffmpeg"
fi
case ":$PATH:" in
  *":$bin:"*) t "Hotovo, zkus: hikconv --help" \
    "Done, try: hikconv --help" ;;
  *) t "Hotovo. Složka $bin není v PATH, program zatím spouštěj celou cestou: $bin/hikconv" \
    "Done. The folder $bin is not in PATH, so run the program with its full path: $bin/hikconv" ;;
esac
