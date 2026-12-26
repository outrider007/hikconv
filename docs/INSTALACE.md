# Instalace

[English](install.md) · **Česky**

## Co je potřeba

| Co | K čemu | Povinné |
|---|---|---|
| ffmpeg a ffprobe 6.1 nebo novější | skládání MP4 a komprese | ano |
| šifrovací klíč z NVR | odšifrování nahrávek | u šifrovaných nahrávek |
| Go 1.27, na balíčky i Python 3 | sestavení ze zdrojového kódu | jen když nemáš hotový program |
| Claude Desktop nebo Claude Code | ovládání přes Claude | ne |

Klíč je heslo k šifrování streamu nastavené v NVR nebo kameře (Stream Encryption).

## Linux

```bash
./install.sh
```

Skript nepotřebuje sudo. Program sestaví (když chybí Go, použije hotový `dist/hikconv`), zeptá se na klíč a upozorní, pokud chybí ffmpeg. Ten doinstaluješ sám:

- Arch: `sudo pacman -S ffmpeg`
- Debian a Ubuntu: `sudo apt install ffmpeg`. Debian 12 a Ubuntu 22.04 mají starší verzi, se kterou ztrátové režimy a `--vca` nefungují.

| Co | Kde |
|---|---|
| program | `~/.local/share/hikconv/hikconv` |
| klíč | `~/.local/share/hikconv/.env` |
| odkaz pro spouštění | `~/.local/bin/hikconv` |

## Windows

Vyzkoušeno na Windows 10 s Windows PowerShellem 5.1.

1. Stáhni `hikconv-windows.zip` z [Releases](https://github.com/outrider007/hikconv/releases/latest) a rozbal ho.
2. V rozbalené složce otevři PowerShell a spusť:
   ```powershell
   powershell -ExecutionPolicy Bypass -File install.ps1
   ```
3. Zadej klíč. Když chybí ffmpeg, skript nabídne instalaci přes winget.
4. Otevři nové okno PowerShellu a zkus `hikconv --help`.

Skript nepotřebuje práva správce. Program i `.env` s klíčem uloží do `%LOCALAPPDATA%\Programs\hikconv` a tuto složku přidá do PATH. Program není digitálně podepsaný, Windows proto můžou při prvním spuštění zobrazit varování.

## Připojení ke Claude

Nejdřív nainstaluj ffmpeg a pak Claude úplně ukonči a znovu spusť, jinak ho neuvidí.

### Claude Desktop na Windows

Předchozí instalaci nepotřebuje, balíček obsahuje celý program. Je v zipu pro Windows a v Releases i samostatně.

1. Otevři Settings → Desktop app → u Extensions „Manage“ → Advanced settings → Extension Developer → Install Extension… a vyber
   `hikconv.mcpb`. Ve starších verzích je to Settings → Extensions → Advanced settings → Install Extension.
2. Vyber povolené složky, nebo zapni **Všechny složky**, viz [níže](#složky).
3. Vyplň šifrovací klíč. U nešifrovaných nahrávek nech pole prázdné.
4. Rozšíření zapni.

### Claude Code

Nejdřív nainstaluj program podle postupu výše. Za `mcp` pak napiš povolené složky, cesty s mezerou dej do uvozovek.

Linux:

```bash
claude mcp add --scope user hikconv -- ~/.local/bin/hikconv mcp /cesta/k/nahravkam /kam/ukladat
```

Windows (PowerShell):

```powershell
claude mcp add --scope user hikconv -- "$env:LOCALAPPDATA\Programs\hikconv\hikconv.exe" mcp D:\Kamery E:\Vystup
```

Spojení ověříš v Claude Code příkazem `/mcp`.

### Složky

Program čte a ukládá jen v povolených složkách. Když je nechceš vypisovat, zapni v rozšíření **Všechny složky**, nebo napiš
`hikconv mcp --all-folders`. Pak platí:

- Claude smí do všech složek na discích počítače, kam smíš ty. O tom, co udělá, rozhoduje jen schvalování nástrojů v Claude, viz
  [SECURITY.md](../SECURITY.md) (anglicky).
- Na Windows musí být síťové složky (`\\server\složka`, i připojené jako disk) dál mezi povolenými. Na Linuxu přepínač platí i pro připojené
  síťové úložiště.
- Originály zůstávají chráněné a nástroj na mazání souborů program pořád nemá.

## Klíč

Program ho hledá v tomto pořadí:

1. soubor zadaný volbou `--env`
2. proměnná prostředí `SIFROVACI_KLIC`
3. `.env` ve složce, odkud program spouštíš (když nejde přečíst nebo je to složka, program ho s poznámkou přeskočí)
4. `.env` vedle programu (sem ho ukládá instalace)

Soubor obsahuje jeden řádek:

```
SIFROVACI_KLIC=tvůj klíč
```

Za klíč na stejný řádek nic nepiš, ani komentář. Když si soubor na Linuxu vytvoříš ručně, nastav mu práva příkazem `chmod 600 .env`, ať ho nepřečtou ostatní uživatelé počítače.

Klíč nikomu neposílej a nepiš ho do chatu.

## Aktualizace

Spusť instalační skript znovu, klíč zůstane. Na Windows předtím ukonči Claude, jinak soubor s programem nepůjde přepsat. Rozšíření v Claude Desktop aktualizuješ instalací nového `hikconv.mcpb`. Potom začni novou konverzaci, starší nové volby nevidí.

## Odinstalace

Příkazy smažou i uložený klíč. Nahrávek a převedených videí se nedotknou.

- Linux: `rm -r ~/.local/share/hikconv ~/.local/bin/hikconv`
- Windows: smaž složku `%LOCALAPPDATA%\Programs\hikconv` a odeber ji z proměnné Path
- Claude Code: `claude mcp remove --scope user hikconv`
- Claude Desktop: odeber rozšíření na stejném místě, kde se instaluje

## Sestavení

`./build.sh` vytvoří v `dist/`:

| Soubor | Obsah |
|---|---|
| `hikconv` | program pro Linux |
| `hikconv.exe` | program pro Windows |
| `hikconv.mcpb` | rozšíření pro Claude Desktop na Windows |
| `hikconv-windows.zip` | program, instalační skript, rozšíření a návody pro Windows |
| `THIRD_PARTY_NOTICES.txt` | licence použitých knihoven, šíří se spolu s programem |

Testy spustíš příkazem `go test ./...`.
