# Printer protocol notes

Bytes are in hex. Only the D30 has been confirmed on hardware by this project;
the rest comes from the projects credited in the README. The code is in
`internal/phomemo/job.go`.

## Image block

Every family except TSPL sends the label as a 1-bit picture with the ESC/POS
command `GS v 0`:

    1d 76 30 00  <bytes per row, 2 bytes>  <rows, 2 bytes>  <image data>

Numbers are little-endian. The leftmost dot is the highest bit, and 1 is black.

## Families

| Family | Before the image | After the image |
|---|---|---|
| D-series (D30) | `1b 37 07 heat 02`, `1f 11 media`, `1f 11 24 00`, `1b 40` | `1b 64 00` |
| M110, M220 | `1b 4e 0d speed`, `1b 4e 04 density`, `1f 11 media` | `1f f0 05 00 1f f0 03 00` |
| M200, M250, M03, T02 | `1b 40`, `1b 37 07 heat 02`, `1d 7c density` | `1b 4a 20` |
| M02 | `10 ff fe 01`, `1b 40`, `1b 37 07 heat 02` | `1b 64 02` |
| M04 | `1f 11 02 density`, `1f 11 37 heat`, `1f 11 media`, `1f 11 35 00` | `1b 64 02` twice |
| P12, A30 | status queries, `1f 11 02 density`, `1b 40` | `1b 64 0d` twice |
| D520, PM-241 | TSPL text commands, with 0 as black | `PRINT 1` |

- Media is `0a` for labels with gaps, `0b` for continuous tape, `26` for marks.
- D-series, P12 and A30 labels leave sideways, so the picture is turned a
  quarter turn clockwise first.
- The M02 gets at most 255 rows per block. The M04 must get just one block.

## Replies

Replies look like `1a <type> <data>`.

| Query | Reply | Meaning |
|---|---|---|
| `1f 11 08` | `1a 04 nn` | battery percent; `a1` to `a4` mean 10, 5, 3 and 0 |
| `1f 11 11` | `1a 06 nn` | paper; `88` means out |
| `1f 11 12` | `1a 05 nn` | cover; `98` open, `99` closed |
| `1f 11 07` | `1a 07 ...` | firmware version |
| `1f 11 09` | `1a 08 ...` | serial number |
| (after a job) | `1a 0f 0c` | printing finished |
| (after a job) | `1a 0b b8` | job cancelled |

The D30 reports its cover as open even when it is shut.

## Connections

- **Classic Bluetooth:** RFCOMM channel 1, no pairing needed. The D30 announces
  both kinds of Bluetooth. BlueZ then picks classic, so an LE connection never
  finishes; the program tries classic first on that model.
- **Bluetooth LE:** service `ff00`, write to `ff02`, replies on `ff03`.
- Both send up to 128 bytes at a time with 20 ms pauses, because some printers
  drop data that arrives faster. Closing the connection before the printer has
  finished can cut the label short.

## Adding a printer

1. Add an entry to `Models` in `internal/phomemo/models.go`. If it speaks one of
   the families above, that is all it needs.
2. For a new family, add a `Protocol` and a case in `Build`, with a test.
3. Compare the bytes without a printer: `labelprint print x --model ID --via job.bin`.
