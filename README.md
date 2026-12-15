# wdgt

Tiny always-on-top CPU / GPU / RAM / battery monitor for Windows 11, written in Go with raw Win32 and GDI+ (no CGO, no dependencies, ~4 MB exe with the fonts built in).

Colors everywhere: blue = normal, amber = busy (60%+), red-orange = hot (85%+), green bolt = charging. GPUs are tagged **i** (integrated, blue) and **d** (dedicated, orange); a moon means the dGPU is asleep.

## Widget styles (right-click → Settings…)

| Style | What it is |
|---|---|
| **Capsule** (default) | One pill: CPU with a 15 s sparkline, i/d GPU chips, a RAM mini bar, and a battery glyph with charge rate and time |
| **Classic** | The original one-line text bar |
| **Rings** | A ring per metric, the number inside; battery ring shows a bolt and the rate underneath |
| **Orbit** | 72 px concentric rings (CPU / GPU / RAM) with a small legend |
| **Panel** | Mini dashboard: 60 s history chart per metric, GPU names, RAM in GB, and a battery block with Wh and voltage. Click its header to collapse |
| **Edge strip** | A 4 px line at the top of the screen; hover and it animates open at full opacity |
| **Side tab** | A 34 px tab on the right or left edge; hover to slide out labels. Drag it up/down, or across the screen to dock on the other side |

**Click** the widget to open Task Manager (or bring it to the front); dragging still moves it, since a press only counts as a click if the mouse doesn't move. Turn this off with Settings → Click opens Task Manager.

Every option lives in the **Settings** window: style, size (S / M / L / XL), opacity, background panel, history lines, separate iGPU / dGPU, each tray icon, show widget, lock position, click opens Task Manager, click-through, Start with Windows and refresh rate. Changes apply instantly; Esc or clicking outside closes it. The right-click menu only has Settings…, Show/Hide widget and Exit.

## Tray icons

One icon each for CPU, iGPU, dGPU, RAM and battery: the number in its load color with a fill line underneath; GPU icons have an i/d corner tag. Hovering an icon opens a detail card (history chart, both GPUs, GB in use, or battery rate, time, Wh and voltage). Double-click toggles the widget; right-click opens the menu.

Windows 11 hides new tray icons in the `^` overflow. To pin them, drag them onto the taskbar, or turn on **wdgt** under Settings → Personalization → Taskbar → Other system tray icons.

## Build & run

```powershell
go build -ldflags "-H windowsgui -s -w" -o wdgt.exe .
.\wdgt.exe
```

Settings are saved in `%APPDATA%\wdgt\config.json`. Menu commands can also be sent as `WM_COMMAND` to the `wdgtBar` window (e.g. 800 opens Settings…).

## Releases

Download the latest zip from [Releases](https://github.com/AbrarDW/wdgt/releases). To publish a new one, push a version tag; [release.yml](.github/workflows/release.yml) tests, builds and uploads it:

```powershell
git tag v1.0.0
git push origin v1.0.0
```

Tags with a hyphen (`v1.1.0-beta.1`) become pre-releases. Running the workflow by hand from a branch only does a test build.

## Fonts

Text uses **Inter** and tray digits use **Barlow Semi Condensed**, matching the mockups. Both are embedded from [fonts/](fonts) (SIL Open Font License, see the LICENSE files there) and loaded privately for the app only.

## Data sources

| Metric | Source |
|---|---|
| CPU | PDH `\Processor Information(_Total)\% Processor Time`, the counter current Windows 11 Task Manager uses |
| GPU | PDH `\GPU Engine(*)\Utilization Percentage`, the busiest engine per adapter (Task Manager's method). Adapter names and integrated/dedicated come from DXGI. |
| RAM | `GlobalMemoryStatusEx` |
| Battery | Battery driver IOCTLs: capacity, signed charge/discharge rate in mW, and voltage. Falls back to `GetSystemPowerStatus`. |

## Tests

- `go test -v -run Sample .` prints one live sample of every metric.
- `$env:WDGT_STYLE_OUT="<folder>"; go test -run "Styles|Icons" .` renders every style, hover state, hover card, the Look window and the tray icons to PNG sheets in that folder.
