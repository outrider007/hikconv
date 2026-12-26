# hikconv

A CLI and MCP server in Go: converts encrypted recordings (H.265, H.264) from a Hikvision NVR to ordinary MP4. ffmpeg does the muxing and encoding.
The program and the docs are in English and Czech.

| Path | What it does |
| --- | --- |
| `main.go`, `env.go` | command line, loading the key |
| `internal/hik/` | reads the program stream, decrypts, collects damage statistics and VCA lines |
| `internal/convert/` | runs ffmpeg, draws VCA lines, checks the result, dates, output names |
| `internal/lang/` | picks the language, a test checks the translations |
| `internal/mcpserver/` | tools for Claude, job queue, allowed folders |
| `mcpb/`, `build.sh` | extension for Claude Desktop, packages in `dist/` |
| `install.sh`, `install.ps1` | per-user installers without root |

## Rules

- The key is in `.env` as `SIFROVACI_KLIC`. Never print it or put it into logs, errors, process arguments or tests.
- Never commit real recordings, camera names or real recording times. Tests use made-up data; those that need real samples look into `vzorky/`
  and skip when it is empty.
- The program never changes or deletes the originals.
- Damage and missing data must never pass silently: `hik.Stats` and the length from the file name become warnings in `convert`.
- Do not take Hikvision software apart to learn about the format. What we know is in [docs/format.md](docs/format.md).
- The VCA overlay is in the output only with `--vca`, never by default.
- Every output has `com.apple.quicktime.make` = `Hikvision` and `com.apple.quicktime.model` = camera name, Immich filters by them (tried in Immich).
  The name comes from the file name (`NVR_Yard_NVR_2026…`), otherwise from `--camera` or `camera` in MCP; `20260110_2026…` has none. Never guess it.
- Claude using the MCP server does not see the `.md` files. What it must know belongs in `instructions` in `internal/mcpserver/server.go` and in the
  tool descriptions in `tools.go`.
- Keep both languages alike: `README.md` and `README.cs.md`, `docs/install.md` and `docs/INSTALACE.md`, `docs/guide.md` and `docs/NAVOD.md`. A changed
  option also goes into the help in `main.go`.
- Every message has both languages side by side: `lang.T("česky", "English")`, `lang.NewError`. Text that only Claude reads (tool descriptions,
  instructions) is in English.
- `install.ps1` must keep its UTF-8 BOM for Windows PowerShell 5.1.
- On Windows version 0.2.0 was tried by hand on Windows 10, with the command line and with Claude Desktop; newer changes are only built and vetted there.

## Commands

- `go vet ./... && GOOS=windows go vet ./... && go test ./...`
- `./build.sh` builds everything into `dist/`
