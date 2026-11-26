# Foreground TUI · SVG review

Open [`index.html`](index.html) in a browser. Select a frame or replay the boot animation using the controls **outside** the terminal. No server, install, or running cardBot required. Each drawing also opens on its own:

| Moment | Frames |
| --- | --- |
| Startup · 80×24 | [Original checklist in motion](frames/startup.svg) · [Offline](frames/startup-offline.svg) · [Optional freeware greeting](frames/startup-greeting.svg) · [Inline details](frames/startup-options.svg) |
| Arrival · 80×24 | [Nikon detected → file count → scan complete](frames/card-arrival.svg) |
| Reader · 96×30 | [Volume title](frames/reader.svg) · [After editing the alias and destination](frames/reader-aliased.svg) |
| Settings · 80×24 | [Shared Destination](frames/settings-destination.svg) · [Long per-card Alias](frames/settings-alias.svg) |
| Transfer · 80×24 | [Copy in progress](frames/copying.svg) |

The boot sequence is drawn from `cmd/boot.go`, `cmd/root.go`, `app/app.go` and `app/handlers.go` at `4134d92`. The update timing and card events are fixtures, not live probes. Reduced-motion viewers get the settled checklist and scan result. The reader data comes from the README screenshot; the transfer numbers are illustrative. Settings and contributions are design states only.

To revise the cell layouts or shared colors, edit `draw.py` and run `python3 prototypes/tui-review/draw.py` from the repository root. It uses only the standard library and writes only the SVG frames here. Nothing in this directory is linked into the CLI.
