# label-maker

`labelprint` is a Linux command-line tool that prints text, QR codes, barcodes
and pictures on Phomemo Bluetooth label printers, the ones that normally need
the "Print Master" phone app.

| | |
|---|---|
| ![QR code, text and a tree](docs/images/qr-text-image.png) | ![The same with the tree first](docs/images/image-text-qr.png) |
| ![Framed text](docs/images/text.png) | ![Barcode](docs/images/barcode.png) |

## What works

- **Phomemo D30:** prints real labels, over classic Bluetooth.
- **Other models** (P12, A30, M02, M03, M04, M110, M120, M200, M220, M250, M260,
  T02, D520, PM-241 and relatives): written from published protocol notes but
  never tried on the real thing. `labelprint models` lists them all.
- **Bluetooth LE printing:** tested only against a simulated printer.
- **Linux only.** The Bluetooth code does not build on macOS or Windows.

## Install

You need Go 1.27 or later, and BlueZ (the usual Linux Bluetooth service).

    git clone https://github.com/nod/label-maker
    cd label-maker
    make

The result is one self-contained program. Copy it somewhere on your `PATH`,
such as `~/.local/bin`, to run it as plain `labelprint`.

To build for other machines, run `make dist`:

| File | For |
|---|---|
| `dist/labelprint-linux-amd64` | ordinary PCs |
| `dist/labelprint-linux-arm64` | Raspberry Pi 3 or later (and Zero 2) with a 64-bit system |

`uname -m` on the Pi should say `aarch64`. The Pi needs only the one file; it
does not need Go.

## First print

1. Turn the printer on, load labels, and close the phone app. The printer talks
   to one device at a time, so turn off the phone's Bluetooth if in doubt. There
   is no need to pair it.
2. `./labelprint setup --size 40x12` finds the printer and remembers it. Use
   your own label's size in mm, as you read it: width first, then height.
   If the name does not give the model, add `--model`.
3. `./labelprint test` prints a framed label with a QR code. All four sides of
   the frame should show.

## Everyday use

    labelprint print "Hello"
    labelprint print "Box 12\nChristmas lights" --qr https://example.com/12
    labelprint print "Box 12" --image tree.png --no-dither
    labelprint print --barcode BOX-0012
    labelprint print "Spare keys" --border --copies 3
    date | labelprint print -
    labelprint print "Hello" --preview hello.png    # look before you print

A QR code, text and a picture can share a label. `--order` sets their order from
left to right:

    labelprint print "Box 12" --qr https://example.com/12 --image tree.png
    labelprint print "Box 12" --qr https://example.com/12 --image tree.png --order image,text,qr

| Command | What it does |
|---|---|
| `print` | print a label, or save it as a picture with `--preview` |
| `test` | print a test label |
| `setup` | find the printer, and save the options given with it |
| `scan` | list nearby Bluetooth devices, marking printers |
| `info` | show battery, paper, firmware and serial number |
| `models` | list supported printers |

### What goes on the label

| Option | Meaning |
|---|---|
| `--qr TEXT` | add a QR code |
| `--image FILE` | add a PNG, JPEG, GIF or WebP picture |
| `--barcode TEXT` | add a Code 128 barcode; needs the label to itself, apart from text |
| `--order LIST` | order of the parts, such as `image,text,qr` |
| `--no-dither` | plain black and white pictures; best for icons and logos |
| `--font NAME` | `bold` (default), `regular`, `mono`, or a TTF or OTF file |
| `--font-size N` | size in points; by default text is as large as fits |
| `--align SIDE` | `left`, `center` or `right` |
| `--border` | draw a frame |
| `--margin MM` | blank edge, 1 mm by default |
| `--copies N` | number of labels |
| `--preview FILE` | save a PNG instead of printing |

### Printer options

Give these to `setup` once to make them the default, or to a single `print`.

| Option | Meaning |
|---|---|
| `--size WxH` | label size in mm |
| `--media TYPE` | `gap`, `continuous` or `mark` |
| `--density N` | darkness, 1 to 8 (default 6) |
| `--start MM` | start printing later along the label |
| `--shift MM` | move the print across the print head |
| `--flip` | turn the label upside down |
| `--model ID` | printer model |
| `--addr ADDRESS` | Bluetooth address |
| `--via HOW` | `ble`, `classic`, or a path such as `/dev/usb/lp0` or `job.bin` |

`setup` saves to `~/.config/labelprint/config.json`. Running it again keeps what
was saved and changes only what you give it. Delete the file to start afresh.

## Troubleshooting

| Problem | Try |
|---|---|
| Printer not found | close the phone app, move closer, run `labelprint scan` |
| Label starts before the paper does | `--start 2` |
| Print drifts from label to label | check `--size`; do not use `--media continuous` on labels with gaps |
| Gapless tape stops short of the cutting edge | `--media continuous` |
| Too far to one side | `--shift 1` or `--shift -1` |
| Upside down | `--flip` |
| Too light or too dark | `--density 8` or `--density 4` |
| Blank or garbled | a different `--model` |
| QR code will not scan | shorten its content, which makes the squares bigger |
| "The font has no ..." | use `--font` with a font that has that character; most emoji will not print |
| Found, but will not print | `--via classic` or `--via ble` |

These printers use heat-sensitive labels, not ink. Sunlight, high heat, oil and
rubbing fade them over time.

## Development

    make test

This runs every test, in parallel. The Bluetooth tests need `dbus-daemon`, which
they use to run a pretend BlueZ and printer, and are skipped without it. The
QR code and barcode tests read the finished labels back with a separate decoder.

| Path | Contents |
|---|---|
| `main.go` | command line and settings |
| `internal/render` | draws labels |
| `internal/phomemo` | printer models and the bytes each one expects |
| `internal/transport` | Bluetooth LE, classic Bluetooth, and files |
| `docs/protocol.md` | how the printers are driven, and how to add one |

## Credits

Protocol details come from the reverse engineering in
[phomemo-tools](https://github.com/vivier/phomemo-tools),
[phomymo](https://github.com/transcriptionstream/phomymo),
[phomemo_d30](https://github.com/polskafan/phomemo_d30) and
[pyphomemo](https://github.com/mkuhlmann/pyphomemo).

The code here was written from scratch; only the printer commands come from them.

## License

[MIT](LICENSE)
