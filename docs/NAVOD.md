# Návod

[English](guide.md) · **Česky**

Instalace je popsaná v [INSTALACE.md](INSTALACE.md). Hlášení jsou na českém systému česky, jinde anglicky; změní to proměnná prostředí
`HIKCONV_LANG=cs` nebo `en`.

## Co program umí

- Odšifruje nahrávku z NVR a uloží ji jako běžné MP4. H.265 zůstane H.265 a H.264 zůstane H.264, ztrátové režimy ukládají vždy H.265.
- Vynechá privátní data kamery. Čáry detekce (VCA) v obraze nejsou, dokud si o ně neřekneš volbou `--vca`.
- Převede jeden soubor i celou složku s podsložkami. Cizí soubory ve složce přeskočí.
- Zachová obraz beze změny, nebo ho na přání zmenší.
- Zapíše do videa datum, název kamery a výrobce (Hikvision). Datum a název kamery bere z názvu souboru.
- Výsledek zkontroluje (počet snímků a délku) a upozorní na poškozená nebo chybějící místa.
- Originály nemění a existující výstup nepřepíše, dokud to nepovolíš.

## Příkazová řádka

```bash
hikconv nahravka.mp4                      # bez ztráty, uloží vedle originálu
hikconv /cesta/k/nahravkam -o /vystup     # celá složka i s podsložkami
hikconv nahravka.mp4 --plus               # úsporný režim, výrazně menší soubor
hikconv nahravka.mp4 --lossy strong       # silnější ztrátová komprese
```

Na Windows se liší jen cesty. Ty s mezerou dej do uvozovek, **bez zpětného lomítka na konci**:

```powershell
hikconv "D:\Moje kamery" -o "E:\Převedená videa"
```

Převod přerušíš klávesami Ctrl+C, rozdělaný soubor se smaže. Když pak stejný příkaz spustíš znovu, hotové soubory se přeskočí.

| Volba | Co dělá |
|---|---|
| `-o SLOŽKA` | kam ukládat, jinak vedle originálu |
| `--lossy light`, `medium`, `strong` | ztrátová komprese (CRF 26, 28, 32) |
| `--crf N` | vlastní síla komprese 1–51, vyšší číslo znamená menší soubor |
| `--plus` | úsporný režim, sám zapne `--lossy medium` |
| `--vca` | vykreslit do obrazu čáry a oblasti detekce, sám zapne `--lossy light` |
| `--audio flac`, `aac`, `none` | zvuk bez ztráty (výchozí), úsporný, nebo žádný |
| `--camera NÁZEV` | název kamery do údajů o videu, jinak podle názvu souboru |
| `--tz ZÓNA` | časová zóna nahrávek, např. `Europe/Prague`; jinak podle počítače |
| `--env SOUBOR` | soubor s klíčem |
| `--force` | přepsat existující výstup |
| `--json` | výsledek jako JSON, pro skripty |
| `--version` | verze programu |

Návratový kód je 0 v pořádku (i když ve složce žádná nahrávka není), 1 když se něco nepovedlo a 2 při špatném zadání.

Windows PowerShell 5.1 může při ukládání výstupu `--json` do souboru poškodit češtinu. Nejdřív spusť
`[Console]::OutputEncoding = [Text.Encoding]::UTF8`.

### Názvy výstupů

| Režim | Název |
|---|---|
| bez ztráty | `nahravka_h265.mp4`, z H.264 `nahravka_h264.mp4` |
| `--lossy medium` | `nahravka_h265_crf28.mp4` |
| `--plus` | `nahravka_h265plus_crf28.mp4` |
| `--vca` | `nahravka_h265_vca_crf26.mp4` |

Všechny výstupy při `-o` skončí přímo v zadané složce, podsložky se nevytvářejí. Dvě nahrávky se stejným názvem program odmítne, převeď je zvlášť.

## Který režim zvolit

Naměřeno na 4s záběru ve 4K (originál 6,55 MB). VMAF je odhad vnímané kvality, 100 je nejlepší.

| Volba | Velikost | VMAF |
|---|---|---|
| *(žádná)* | 6,50 MB | shodné snímky |
| `--lossy light` | 5,89 MB | 95,5 |
| `--lossy medium` | 4,84 MB | 94,8 |
| `--lossy strong` | 3,11 MB | 92,7 |
| `--plus` | 2,90 MB | 94,1 |
| `--plus --lossy strong` | 1,69 MB | 91,7 |

- **Proč to bez ztráty není menší:** kamera už ukládá komprimovaný obraz. Bezztrátové překódování by soubor zvětšilo, na vzorku asi 17×.
- **`--plus`** je obdoba H.265+: méně klíčových snímků, úspora hlavně na nehybném pozadí. Výsledek je běžné H.265. Přetáčení je o něco pomalejší.
- **Ztrátové režimy jsou pomalé.** Na čtyřjádrovém počítači trvá 4K zhruba 4–5× déle než samotný záznam. Převod bez ztráty je hotový skoro hned.
- **Původní záznam si nech,** pokud může být důležitý jako důkaz.

### Čáry detekce (VCA)

`--vca` vykreslí čáry a oblasti nastavené v kameře modře, stejně jako přehrávač Hikvision. Obraz se kvůli tomu musí znovu kódovat, takže je převod ztrátový a pomalý.

- Nahrávka bez čar skončí chybou, ostatní ze složky se převedou.
- Rámečky kolem pohybujících se lidí a aut se nevykreslí.

## Ovládání z Claude

Napiš normální větou, co chceš:

- „Najdi nahrávky ve složce D:\Kamery.“
- „Převeď včerejší nahrávky bez ztráty do E:\Vystup.“
- „Zmenši tyhle tři nahrávky úsporným režimem.“
- „Jak je daleko převod?“ nebo „Zruš ho.“

| Nástroj | Co dělá |
|---|---|
| `list_recordings` | najde nahrávky, ukáže velikost, datum a hotové výstupy vedle originálu |
| `start_conversion` | spustí převod na pozadí, umí stejné režimy jako příkazová řádka |
| `job_status` | ukáže průběh, výsledky, varování a chyby |
| `cancel_job` | zruší převod, hotové soubory zůstanou |

- Claude vidí názvy, cesty, velikosti, časy a výsledky převodu. Tyto údaje se posílají do služby Claude. Obraz ani klíč jí program nepředává.
- Program pracuje jen v povolených složkách, nebo na všech discích, když zapneš **Všechny složky**, viz [INSTALACE.md](INSTALACE.md#složky). Nemá nástroj na mazání souborů. Existující výstup přepíše jen s `force`.
- Převádí se vždy jeden soubor najednou, i když máš Claude otevřený ve více oknech. Na průběh se Claude zeptej, sám se neozve.
- Claude ví, že pro Immich je výrobce `Hikvision` a model název kamery. Když název kamery v názvu souboru chybí, má se tě zeptat, která to je, a každou kameru převést zvlášť.
- Zavřením Claude se převod zruší a seznam úloh se smaže. Hotové soubory zůstanou.
- claude.ai v prohlížeči program použít nemůže, k souborům ve tvém počítači nemá přístup.

## Immich

Nahraj výsledné MP4. Prohlížeče a telefony bez podpory H.265 dostanou verzi, kterou si Immich překóduje sám podle svého nastavení.

Datum se bere z názvu ve tvaru `…_20260110101500_20260110102000_….mp4`, proto nahrávky před převodem nepřejmenovávej.

Ve filtrech hledání je výrobce `Hikvision` a model je název kamery. NVR ho píše do názvu souboru: z `NVR_Dvur_NVR_2026…` bude `Dvur`. V názvech
jako `20260110_2026…` chybí, proto ho zadej sám. Platí pro všechny soubory v tom příkazu:

```bash
hikconv 20260110_20260110101500_20260110102000_1.mp4 --camera "Dvůr"
```

Videa převedená starší verzí tyhle údaje nemají. Převeď je znovu s `--force` a nahraj nové soubory.

## Když něco nefunguje

| Hlášení | Co s tím |
|---|---|
| nenašel jsem ffmpeg a ffprobe | nainstaluj ffmpeg a otevři nové okno terminálu, případně restartuj Claude |
| chybí šifrovací klíč | doplň `.env`, viz [INSTALACE.md](INSTALACE.md#klíč) |
| klíč k této nahrávce nesedí | zkontroluj překlepy a jestli se klíč v NVR od pořízení záznamu nezměnil |
| část nahrávky nejde odšifrovat | tato část ve výstupu chybí: data jsou poškozená, nebo se během nahrávání změnil klíč; při změně klíče stáhni úsek po změně zvlášť a převeď ho s novým klíčem |
| výstup už existuje | nahrávka je převedená; přepsat ji jde volbou `--force` |
| nepodporovaný formát obrazu | nahrávka není v H.265 ani v H.264 |
| formát obrazu se během nahrávky změnil | kamera se přepnula mezi H.264 a H.265; stáhni zvlášť část před změnou a po ní |
| čáry VCA nejde přečíst | kamera je ukládá způsobem, který program nezná, nebo jsou poškozené; převeď nahrávku bez `--vca` |
| nejsou uložené žádné čáry VCA | kamera nemá čáry detekce nastavené; převeď nahrávku bez `--vca` |
| uvozovka uprostřed cesty | vynech zpětné lomítko před koncovou uvozovkou |
| cesta vede na síťové úložiště | přidej síťovou složku mezi povolené, **Všechny složky** platí jen pro disky počítače |
| soubor není nahrávka z Hikvision | soubor má jiný formát, možná už je převedený |
| poslední snímek byl neúplný | běžné, NVR konec souboru usekává; chybí jen ten snímek |
| nahrávka je poškozená | převede se, co jde přečíst; zkus ji z NVR stáhnout znovu |
| možná se z NVR nestáhla celá | obraz končí dřív, než říká název souboru; stáhni nahrávku znovu |
| posledních … s nahrávky nešlo přečíst | konec ve výstupu chybí; zkus nahrávku z NVR stáhnout znovu |
| časové značky v nahrávce nenavazují | program je srovnal, aby šel obraz přehrát, třeba po restartu kamery; skutečný čas a délka můžou být jiné |
| čas v názvu spadá do hodiny, která se opakuje | při konci letního času nejde délku ověřit s jistotou; porovnej ji s NVR |
| v obraze jsou časové mezery | kamera tehdy nenahrávala, nebo v souboru chybí data; porovnej to s přehráváním v NVR |
| začátek nahrávky nejde přehrát | nahrávka nezačíná klíčovým snímkem; při stahování z NVR vyber o pár sekund dřívější začátek |
| zvuk je v nepodporovaném formátu | program umí jen G.711, tento zvuk ve výstupu není; pro další nahrávky nastav v kameře G.711 |
| výstupnímu souboru nešlo nastavit datum změny | nevadí, na síťových discích je to běžné; datum je zapsané uvnitř MP4 |
| nejde přečíst | soubor nebo složka se přeskočila: chybí práva, používá ji jiný program, nebo je vadný disk |
| chybí zvuk v přehrávači | přehrávač neumí FLAC, převeď s `--audio aac` |

Program pozná chybějící úseky a větší poškození, ale ne všechno: pár přepsaných bajtů uvnitř snímku se projeví jen vadou v obraze, bez varování. U důležitého záznamu výsledek přehraj a originál si nech.

Soubor `*.part.mp4` je rozdělaný převod. Zůstane jen po násilném ukončení, nebo když hotový výsledek nešlo uložit pod správným názvem. Program v tom případě vypíše, kde je: přejmenuj ho, nebo ho po novém převodu smaž.
