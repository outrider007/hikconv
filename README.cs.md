# hikconv

[English](README.md) · **Česky**

Převádí šifrované nahrávky z tvého NVR Hikvision do běžného MP4, které přehraje počítač i telefon a které jde rovnou nahrát do
[Immich](https://immich.app). Pro Linux a Windows, z příkazové řádky nebo přes Claude.

- Odstraní šifrování **tvým vlastním klíčem** a vynechá čáry chytré detekce (VCA). S `--vca` je do obrazu vykreslí.
- Ve výchozím stavu je bez ztráty: obraz se jen přebalí, každý snímek zůstane shodný.
- Na přání soubory zmenší, s `--plus` na méně než polovinu.
- Originály nikdy nemění ani nemaže.
- Datum a název kamery bere z názvu souboru, takže Immich zařadí video ke správnému dni a umí filtrovat podle kamery.
- Upozorní, když je nahrávka poškozená, useknutá nebo má mezery.

Stav: začátek. Vyvíjeno na Arch Linuxu a vyzkoušeno na Windows 10, s nahrávkami H.265 a H.264 z jednoho NVR. Zkušenosti s jinými modely
uvítám. Program mluví česky a anglicky.

## Instalace

```sh
git clone https://github.com/outrider007/hikconv && cd hikconv
./install.sh
```

Potřebuje `ffmpeg` 6.1 nebo novější a Go 1.27, práva správce ne. Skript se zeptá na šifrovací klíč z NVR.

Pro Windows si stáhni `hikconv-windows.zip` z [Releases](https://github.com/outrider007/hikconv/releases/latest): je v něm program, instalace i rozšíření pro Claude
Desktop. Postup je v [docs/INSTALACE.md](docs/INSTALACE.md).

## Použití

```sh
hikconv nahravka.mp4                     # bez ztráty, uloží vedle originálu
hikconv /cesta/k/nahravkam -o /vystup    # celá složka i s podsložkami
hikconv nahravka.mp4 --plus              # úsporný režim
```

Naměřeno na 4s záběru ve 4K o velikosti 6,55 MB. VMAF je odhad vnímané kvality, 100 je nejlepší.

| Volba | Velikost | VMAF |
| --- | --- | --- |
| *(žádná)* | 6,50 MB | shodné snímky |
| `--lossy medium` | 4,84 MB | 94,8 |
| `--plus` | 2,90 MB | 94,1 |

Všechny volby, režimy a hlášení: [docs/NAVOD.md](docs/NAVOD.md).

## S Claude

hikconv je zároveň místní MCP server pro Claude Desktop a Claude Code. Pak stačí napsat:

> Najdi nahrávky ve složce D:\Kamery a včerejší převeď bez ztráty.

Claude vidí názvy, cesty, velikosti, časy a výsledky, a ty se posílají do služby Claude. Obraz ani klíč mu program nepředává. Pracuje jen ve
složkách, které povolíš, nebo ve všech, když to zapneš, a nemá nástroj na mazání souborů.

## Omezení

- Jen obraz v H.265 a H.264 a zvuk G.711. Jiné formáty program odmítne.
- `--vca` vykreslí čáry a oblasti nastavené v kameře, ne rámečky kolem pohybujících se lidí a aut.
- Pár přepsaných bajtů uvnitř snímku se projeví jen vadou v obraze, bez varování.

## Odpovědné použití

hikconv je určený pro **vlastní nahrávky, nebo ty, se kterými smíš pracovat, a pro klíč, který máš oprávněně**. Klíče nehádá ani neláme a
k žádnému zařízení se nepřipojuje.

- **Nepoužívej ho k ničemu nezákonnému**: k otevření nahrávek získaných bez povolení, ke špehování, pronásledování, obtěžování ani vydírání.
- Za to, že smíš video pořídit, uchovávat a sdílet, odpovídáš ty. Když kamera zabírá ulici nebo cizí pozemek, výjimka z GDPR pro
  domácnost obvykle neplatí.
- Nezveřejňuj videa s lidmi bez zákonného důvodu nebo jejich souhlasu.
- Když může nahrávka sloužit jako důkaz, nech si originál. Převedený soubor ho nenahradí.
- K hlášení chyb nikdy nepřikládej záběry, klíče ani názvy kamer.

Je to volný koníček pod [licencí MIT](LICENSE): dostáváš ho tak, jak je, bez jakékoli záruky. Používáš ho na vlastní riziko a autor
neodpovídá za škody, ztracená data ani zneužití.

## Zdroje

Způsob šifrování pochází z veřejného projektu [pyEzvizApi](https://github.com/RenierM26/pyEzvizApi) (Apache-2.0) a z rozboru vlastních
nahrávek, kód převzatý není. Podrobnosti jsou v [docs/format.md](docs/format.md) (anglicky). Licence knihoven jsou v `THIRD_PARTY_NOTICES.txt`,
který vzniká při sestavení a je součástí balíčků.

Nezávislý projekt, nesouvisí s firmami Hikvision a Anthropic a není jimi schválený. Hikvision je ochranná známka svého vlastníka.
