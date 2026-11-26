"""Redraw the review SVGs: python3 prototypes/tui-review/draw.py (stdlib only).

These are drawings on a 10 x 20 pixel character grid, not a cardBot frontend.
Each SVG is self-contained so it also works outside the review gallery.
"""
from html import escape
from pathlib import Path


OUT = Path(__file__).resolve().parent / 'frames'
BG, PANEL, FIELD, FOCUS = '#232432', '#2a2b3b', '#36384b', '#42465c'
FG, DIM, RULE, GOLD = '#ececf4', '#a9abbe', '#56586e', '#f3d897'
VERSION = '0.1.0-dev'
VOLUME, DEVICE = 'NIKON Z 9', 'disk4s1'
DEST, EDITED_DEST = '~/Pictures/CardBot', '~/Pictures/CardBot/Day 02'
ALIAS = 'Blue tape — stage right — second camera, Saturday evening'
CSS = '''text { font: 16px Menlo, Consolas, "Liberation Mono", monospace; white-space: pre; }
.heavy { font-weight: bold; }'''
# Non-animating SVG viewers (and reduced-motion users) see the settled transcript.
MOTION = '''.transient, .f1, .f2, .f3 { opacity: 0; }
@media (prefers-reduced-motion: no-preference) {
  @keyframes appear { from {opacity:0} to {opacity:1} }
  @keyframes retire { from {opacity:1} to {opacity:0} }
  @keyframes tick { 0% {opacity:1} 25%,100% {opacity:0} }
  .f0,.f1,.f2,.f3 { animation: tick .4s step-end infinite; }
  .f1 { animation-delay:-.3s } .f2 { animation-delay:-.2s } .f3 { animation-delay:-.1s }
  .start-spin { animation: retire .3s step-end both; }
  .start-done,.check-row { animation: appear .3s step-end both; }
  .check-spin { animation: retire 1.1s step-end both; }
  .check-done,.scan-row { animation: appear 1.1s step-end both; }
  .n100 { animation: retire .1s step-end both; }
  .n1200 { animation: appear .1s step-end both, retire .2s step-end .1s forwards; }
  .n2800 { animation: appear .3s step-end both, retire .1s step-end .3s forwards; }
  .analyzed { animation: appear .4s step-end both; }
}'''


def txt(c, r, s, color=FG, cls=''):
    weight = f' class="{cls}"' if cls else ''
    return (f'<text x="{c*10}" y="{r*20+15}" fill="{color}"{weight} '
            f'textLength="{len(s)*10}" lengthAdjust="spacingAndGlyphs">{escape(s)}</text>')


def box(c, r, w, h, color, extra=''):
    attrs = ' ' + extra if extra else ''
    return f'<rect x="{c*10:g}" y="{r*20:g}" width="{w*10:g}" height="{h*20:g}" fill="{color}"{attrs}/>'


def group(items, cls=''):
    return (f'<g class="{cls}">' if cls else '<g>') + '\n' + '\n'.join(items) + '\n</g>'


def rule(c, r, w):
    return f'<path d="M{c*10} {r*20+0.5}h{w*10}" fill="none" stroke="{RULE}"/>'


def write(name, title, desc, items, cols=80, rows=24, defs='', css=''):
    svg = f'''<svg xmlns="http://www.w3.org/2000/svg" width="{cols*10}" height="{rows*20}" viewBox="0 0 {cols*10} {rows*20}" role="img" aria-labelledby="title description">
<title id="title">{escape(title)}</title>
<desc id="description">{escape(desc)}</desc>
<defs>{defs}</defs>
<style>{CSS}\n{css}</style>
{box(0, 0, cols, rows, BG)}
{chr(10).join(items)}
</svg>
'''
    (OUT / f'{name}.svg').write_text(svg, encoding='utf-8')


# Exact half-block cells and gradient endpoints from cmd/boot.go at 4134d92.
LOGO = ('▄▀▀▀▀ ▄▀▀▀▄ █▀▀▀▄ █▀▀▀▄ █▀▀▀▄ ▄▀▀▀▄ ▀▀█▀▀',
        '█     █▀▀▀█ █▀▀▀▄ █   █ █▀▀▀▄ █   █   █  ',
        ' ▀▀▀▀ ▀   ▀ ▀   ▀ ▀▀▀▀  ▀▀▀▀   ▀▀▀    ▀  ')
GRADIENT = '<linearGradient id="ink" gradientUnits="userSpaceOnUse" x1="15" x2="415"><stop stop-color="#ff99ff"/><stop offset="1" stop-color="#2472c8"/></linearGradient>'


def logo():
    pieces = []
    for y, line in enumerate(LOGO, 1):
        for x, ch in enumerate(line, 1):
            if ch != ' ':
                h = 20 if ch == '█' else 10
                pieces.append(f'M{x*10} {y*20+(10 if ch == "▄" else 0)}h10v{h}h-10z')
    return '<path fill="url(#ink)" d="' + ' '.join(pieces) + '"/>'


def spinner(c, r):
    return group([txt(c, r, ch, FG, f'f{i}') for i, ch in enumerate('|/-\\')])


def stamp(r, second):
    return txt(0, r, f'[2026-03-11T14:32:{second:02d}]', DIM)


def boot(name, note='', offline=False, arrival=False):
    items = [logo()]
    r = 4
    if note:
        items.extend([txt(1, r, 'cardBot is freeware. No registration needed. Pass a copy to a friend.', DIM),
                      txt(1, r+1, 'Contributions welcome, never required.  [d] ' +
                          ('Less   ' if note == 'details' else 'Details') + '  [i] Ignore for 30 days', DIM)])
        r += 2
        if note == 'details':
            items.extend([txt(3, r, '$1 · $5 · $20 · custom — no reminders for 1 year', DIM),
                          txt(3, r+1, '$50 — no reminders for the life of this version', DIM)])
            r += 2
    start, check, scan = f'Starting cardBot v{VERSION}', 'Checking for updates', 'Scanning'
    x = 22  # one space after the 21-cell timestamp; same-second lines stay indented
    items.extend([stamp(r, 5), txt(x, r, start)])
    mark = '✗ NO SIGNAL' if offline else '✓'
    if arrival:
        items.extend([txt(x+len(start)+1, r, '✓'), txt(x, r+1, check+' ✓'),
                      stamp(r+2, 8), txt(x, r+2, scan+' ✓'),
                      txt(x, r+3, f'"/Volumes/{VOLUME}" ({DEVICE}) detected')])
        for count, cls in [('100', 'n100'), ('1,200', 'n1200'), ('2,800', 'n2800')]:
            items.append(group([stamp(r+4, 8), txt(x, r+4, f'Scanning {count} files')], 'transient '+cls))
        items.append(txt(x, r+4, 'Scanned 3,051 files in 0.4s ✓', FG, 'analyzed'))
    else:
        items.extend([group([spinner(x+len(start)+1, r)], 'transient start-spin'),
                      txt(x+len(start)+1, r, '✓', FG, 'start-done'),
                      group([txt(x, r+1, check), group([spinner(x+len(check)+1, r+1)], 'transient check-spin'),
                             txt(x+len(check)+1, r+1, mark, GOLD if offline else FG, 'check-done')], 'check-row'),
                      group([stamp(r+2, 6), txt(x, r+2, scan), spinner(x+len(scan)+1, r+2)], 'scan-row')])
    title = 'Card arrival' if arrival else 'Startup' + (' · no signal' if offline else '') + (f' · {note}' if note else '')
    desc = ('An arriving Nikon replaces the waiting spinner. The live file count settles to 3,051 files in 0.4 seconds.'
            if arrival else 'The original block logo, timestamped starting and update checks, then a waiting scan spinner. No keypress.')
    if note:
        desc += ' Optional freeware copy appears only in startup text; scanning does not wait for a response.'
    write(name, title, desc, items, defs=GRADIENT, css=MOTION)


# Nikon reader fixture from the README screenshot. Size and file count are separate columns.
DATES = '''2026-03-11|85.3 MB|3
2026-02-27|12.9 GB|418
2026-02-26|28.4 MB|1
2026-02-21|567.2 MB|19
2026-02-10|905.8 MB|29
2026-02-09|33.1 MB|1
2026-01-25|1.7 GB|53
2026-01-10|45.8 GB|1,428
2025-12-18|1.4 GB|45
2025-12-08|1.2 GB|38
2025-12-07|5.1 GB|164
2025-12-03|28.6 MB|1
2025-11-30|629.6 MB|21
2025-11-10|610.1 MB|18
2025-11-07|687.4 MB|23
2025-10-29|1.5 GB|48
2025-10-19|20.9 GB|674
2025-10-18|129.0 MB|4
2025-10-17|2.0 GB|63'''.splitlines()
LENSES = ['24-70mm f/2.8 S', '24mm f/1.8 S', '35mm f/1.8 S', '50mm f/1.8 S', '70-200mm f/2.8 VR S']


def reader(cols=96, rows=30, alias='', dest=DEST):
    right = 46 if cols == 96 else 40
    visible = min(len(DATES), rows-11)
    status = 'Scanned 3,051 files in 0.4s ✓'
    state = 'No recorded ingest'
    items = [box(0, 0, cols, 1, PANEL), txt(2, 0, 'cardBot  /  Reader'), txt(cols-len(status)-2, 0, status, DIM),
             txt(2, 2, alias or VOLUME, GOLD, 'heavy'), txt(cols-len(state)-2, 2, state, DIM),
             txt(2, 3, f'/Volumes/{VOLUME}  ·  {DEVICE}', DIM),
             txt(2, 4, '3,051 photos   0 videos   1 starred   96.0 GB'), rule(2, 5.5, cols-4),
             txt(2, 6, 'DATE GROUPS', GOLD), txt(21, 6, f'1–{visible} / 19', DIM),
             txt(2, 7, f'{"Date":10}  {"Size":>8}  {"Files":>5}  Type', DIM)]
    items.append(box(1, 8, right-4, 1, FIELD))
    for i, line in enumerate(DATES[:visible]):
        day, size, count = line.split('|')
        items.append(txt(2, 8+i, f'{day}  {size:>8}  {count:>5}  NEF'))
    items.extend([f'<path d="M{(right-2)*10+.5} 120V{(rows-2)*20-5}" stroke="{RULE}"/>',
                  txt(right, 6, 'CARD STORAGE', GOLD), txt(right, 7, '96.5 GB / 476.9 GB  (20%)'),
                  box(right, 8.28, 20, .4, FIELD), box(right, 8.28, 4, .4, DIM),
                  txt(right, 10, 'RECORDED LENSES  /  5', GOLD)])
    items.extend(txt(right, 11+i, 'NIKKOR Z '+lens) for i, lens in enumerate(LENSES))
    items.extend([txt(right, 17, 'COPY SETTINGS', GOLD), txt(right, 18, 'Destination', DIM), txt(right, 19, dest),
                  txt(right, 20, 'Timestamp + sequence')])
    if rows == 30:
        items.extend([txt(right, 22, 'Filename preview', DIM), txt(right, 23, 'DSC_8124.NEF'),
                      txt(right, 24, '→ 260311T143205_3049.NEF')])
    items.extend([rule(2, rows-1.5, cols-4),
                  txt(2, rows-1, '[↑↓] Dates   [,] Settings   [a] Copy All   [e] Eject   [x] Exit   [?] Help')])
    return items


def field(name, c, r, w, value, focused):
    # Clip the actual full value; keep the caret in the last visible cell on overflow.
    offset = max(0, len(value)-(w-3)) if focused else 0
    clip = f'<clipPath id="{name}">{box(c+1, r, w-2, 1, "white")}</clipPath>'
    items = [box(c, r, w, 1, FOCUS if focused else FIELD)]
    if value:
        items.append(f'<g clip-path="url(#{name})">{txt(c+1-offset, r, value)}</g>')
    if offset:
        items.append(txt(c, r, '‹', DIM))
    if focused:
        items.append(box(c+1+len(value)-offset, r+.1, .18, .8, GOLD))
    items.append(f'<path d="M{c*10} {(r+1)*20-.5}h{w*10}" stroke="{GOLD if focused else PANEL}"/>')
    return clip, items


def settings(name, editing_alias):
    alias = ALIAS if editing_alias else ''
    dest = EDITED_DEST
    # Same outer bounds in both frames. Everything inside is on an opaque surface.
    items = reader(80, 24, alias, dest)
    items.extend([box(0, 0, 80, 24, '#141421', 'opacity=".63"'), box(4, 4, 72, 16, PANEL),
                  box(4.5, 4.5, 71, 15, PANEL, f'stroke="{DIM}"'),
                  box(6.5, 4, 10, 1, PANEL), txt(7.2, 4, 'Settings', GOLD, 'heavy'),
                  txt(7, 6, 'Destination', DIM), txt(7, 9, 'Connected cards', GOLD),
                  rule(7, 10.25, 66)])
    defs = []

    def addfield(key, c, r, w, val, focus):
        clip, elems = field(key, c, r, w, val, focus)
        defs.append(clip)
        items.extend(elems)

    addfield('dest', 20, 6, 53, dest, not editing_alias)
    cols = [7, 23, 34, 44]
    items.extend(txt(c, 11, s, DIM) for c, s in zip(cols, ['Volume', 'Device', 'ID', 'Alias']))
    for row, values in enumerate([(VOLUME, 'disk5s1', 'UUID'), (VOLUME, DEVICE, 'Serial'),
                                  ('CAMERA_SD', 'disk6s1', 'None')], 12):
        items.extend(txt(c, row, s) for c, s in zip(cols, values))
    addfield('white', 44, 12, 29, 'White tape — backup', False)
    addfield('blue', 44, 13, 29, alias, editing_alias)
    items.extend([txt(45, 14, 'Unavailable', DIM), txt(7, 16, 'Changes apply as you type.', DIM),
                  txt(7, 18, '[Tab] Next   [Shift+Tab] Previous   [Esc] Back')])
    title = 'Settings · ' + ('Alias' if editing_alias else 'Destination')
    write(name, title, 'Shared destination above three connected volumes. '
          'Aliases are per card; the card without an ID has no editable alias. '
          + ('Long input scrolls to the caret inside the fixed field.' if editing_alias else 'The destination field has focus.'),
          items, defs='\n'.join(defs))


def copying():
    items = [box(0, 0, 80, 1, PANEL), txt(2, 0, 'cardBot  /  Copy'), txt(58, 0, 'Transfer in progress', DIM),
             txt(2, 2, VOLUME, GOLD, 'heavy'), txt(2, 3, f'/Volumes/{VOLUME}  ·  {DEVICE}', DIM),
             rule(2, 5.5, 76), txt(2, 7, 'COPY ALL', GOLD), txt(2, 9, 'Destination', DIM), txt(16, 9, EDITED_DEST),
             txt(2, 10, 'Naming', DIM), txt(16, 10, 'Timestamp + sequence'),
             txt(2, 13, '38.4 GB of 96.0 GB'), txt(73, 13, '40%', GOLD),
             box(2, 14.1, 75, .7, FIELD), box(2, 14.1, 30, .7, GOLD),
             txt(2, 16, '1,220 / 3,051 files'), txt(41, 16, '280 MB/s', DIM),
             rule(2, 21.5, 76), txt(2, 22, '[\\ + Enter] Cancel copy')]
    write('copying', 'Copy in progress · fixture', 'Proposed copy view: destination, byte progress, file count and transfer rate. Only the cancel command is shown during transfer.', items)


if __name__ == '__main__':
    OUT.mkdir(exist_ok=True)
    boot('startup')
    boot('startup-offline', offline=True)
    boot('startup-greeting', note='greeting')
    boot('startup-options', note='details')
    boot('card-arrival', arrival=True)
    for name, alias, dest in [('reader', '', DEST), ('reader-aliased', ALIAS, EDITED_DEST)]:
        write(name, 'Reader · '+(alias or VOLUME), 'Nikon Z 9 fixture: 19 date groups and five lenses, storage, shared copy destination and filename preview.', reader(alias=alias, dest=dest), 96, 30)
    settings('settings-destination', False)
    settings('settings-alias', True)
    copying()
