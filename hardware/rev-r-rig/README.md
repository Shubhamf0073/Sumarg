# Rev R bench rig: parts and wiring (M8R.20, docs/09 V28)

A wired copy of the Rev R board (docs/12 §0) made from modules on the bench. Firmware for the reader, antenna
switch, modem, accelerometer and door pod (M8R.21 onward) can then run on real hardware before the PCB arrives.
**Every signal uses the schematic R1 GPIO number**, so code written on the rig runs on the board unchanged. Pins go
into `firmware/include/board_pins.h` only after they are measured (CLAUDE.md invariant 8, M8R.21).

Order list: `parts.csv`. Every part number in it is a **candidate**, and "select" means choose one when ordering.
Shubham orders; Claude never commits spend. For R300, SP4T and A7670C ask for the datasheet before paying (§5).

## 1. Block diagram

```
 bench PSU 12/24 V ──F1 1.5 A──D1 SS56──┬── PB1 buck 5 V 3 A ──┬── DK1 5V pin (dev board makes its own 3.3 V)
   (stands in for bus +BATT)            │                      └── LS2 / R300_EN ── RD1 R300 (5 V, ~0.8 A)
                                        ├── BK1 buck 3.8 V 3 A (EN = LTE_PWR_EN) ── C1 1000 µF + C2 100 µF ── LTE1 VBAT
                                        ├── R1 100k/10k ── VBUS_SENSE GPIO1
 SWACC toggle ── 4.7k ── OC1 PC817 ─────┘ (ACC side)      OC1 transistor ── IGN_ON GPIO2 (10k pull-up, LOW = on)

 RD1 RF ──CB2── SW1 common ── port D ──CB1── ANT1          SW1 ports C1, C2, C3 ── TERM1 50 Ω loads (never open)
 DK1 GPIO17/18 ── UART1 ── RD1      DK1 GPIO43/44 ── LS1 (3.3↔1.8 V) ── LTE1 UART      DK1 GPIO9/13 ── ACC1 LIS3DH
```

All grounds are joined at one point near PB1 output: PSU −, both bucks, DK1 GND, RD1, SW1, LTE1, LS1, ACC1 and
the optocoupler's output side. The PC817 LED side is driven from the switched ACC line and goes back to PSU −,
just as on the bus.

## 2. Pin and wiring table (schematic R1 → rig)

| Net (board_pins.h name) | ESP32-S3 GPIO | Direction | Rig connection |
|---|---|---|---|
| VBUS_SENSE | 1 (ADC1) | in, analog | 100 k from +12/24 V (after D1) to GPIO1, 10 k GPIO1→GND, 100 nF across 10 k. 24 V → ≈ 2.2 V |
| IGN_ON | 2 | in, LOW = on | PC817 collector → GPIO2 with 10 k pull-up to 3.3 V, emitter → GND. LED: ACC (SWACC) → 4.7 k → anode, cathode → PSU −, 1N4148 reverse across the LED |
| SCAN_BTN | 4 | in, LOW = pressed | Button GPIO4 → GND, 10 k pull-up to 3.3 V, 100 nF to GND (via POD3 cable if used) |
| DOOR_LED | 5 | out, HIGH = on | Short wires: 330 R + green LED to GND. Over the 4 m cable: NPN (1 k base) sinking LED + 150 R from 3.3 V |
| BUZZER | 6 | out, HIGH = on | NPN 1 k base; active buzzer from 5 V to collector; 1N4148 across the buzzer |
| ACC_INT | 7 | in | LIS3DH INT1 |
| R300_EN | 8 | out | R300 EN pin if it has one; else LS2 load switch on the R300 5 V. Check polarity in schematic R1 |
| I2C_SDA | 9 | i/o | LIS3DH SDA (breakout pull-ups are enough; SDO → GND gives address 0x18) |
| LTE_PWRKEY | 10 | out | As in schematic R1. If it uses an NPN pull-down: GPIO10 → 4.7 k → Q1 base (10 k B-E), collector → PWRKEY, emitter → GND; HIGH = key pressed |
| LTE_PWR_EN | 11 | out, HIGH = on | BK1 EN pin (check the module's EN level; add 100 k pull-down so the modem stays off during boot) |
| LTE_DTR | 12 | out | LS1 channel A→B (3.3 V → 1.8 V) → modem DTR |
| I2C_SCL | 13 | out | LIS3DH SCL |
| LTE_STATUS | 14 | in | Modem STATUS → LS1 channel B→A (1.8 V → 3.3 V). 1.8 V straight in is **not** a valid HIGH for the S3 |
| RFSW_V1 / RFSW_V2 | 15 / 16 | out | SW1 control V1/V2 (truth table from the switch datasheet; check its logic level accepts 3.3 V) |
| R300_RX (U1TXD) | 17 | out | → R300 RX |
| R300_TX (U1RXD) | 18 | in | ← R300 TX. If the R300 UART is 5 V logic: 10 k / 20 k divider into GPIO18, and check that 3.3 V is a valid HIGH for its RX |
| USB D− / D+ | 19 / 20 | — | DK1's native USB port: logs and flashing from the Mac |
| LED_STAT | 38 | out | 330 R + LED to GND |
| TAMPER | 39 | in | Microswitch to GND + 10 k pull-up (open = lid open or closed: check schematic R1) |
| LTE TXD / RXD (UART0) | 43 / 44 | out / in | GPIO43 → LS1 → modem RXD; modem TXD → LS1 → GPIO44 (LS1 B side powered from the modem's VDD_EXT 1.8 V) |

Never use GPIO 26–32 (flash), and keep 0, 3, 45 and 46 free of inputs (strapping pins).

## 3. Safety before first power

1. **RF:** the reader never transmits into an open port. Fit the antenna or a 50 Ω load on **every** SW1 throw
   before R300_EN goes high. Switch V1/V2 only between inventory rounds (docs/14 Rev R note). Use ATT1 or the lowest
   reader power setting for the first desk reads, and keep the antenna a few centimetres from people.
2. **Power:** set the PSU current limit to 2 A and start at 12 V. Set BK1 to 3.8 V and PB1 to 5.0 V with a meter
   **before** connecting the modem and the reader. Put C1 right at LTE1's VBAT pins (the modem draws ~2 A peaks).
3. **Levels:** with the meter, check that nothing above 3.3 V reaches a DK1 pin (R300 TX, VBUS_SENSE at the
   highest PSU voltage, IGN_ON) and that only 1.8 V reaches modem UART, DTR and PWRKEY.
4. Claude never flashes the board (hook). Shubham flashes from the Mac over DK1's native USB.

## 4. Things to check on arrival (each one feeds M8R.21)

- **DK1 UART0:** on the DevKitM-1, GPIO43/44 also go to the on-board USB-UART bridge. Use only the native USB port
  and leave the UART port unplugged. Then check, with the modem disconnected, that GPIO44 idles high and is not
  loaded. If the bridge interferes, move the modem UART to GPIO41 (TX) / GPIO40 (RX) **on the rig only**, and
  record that in the rig's PlatformIO env, not in R1's pins.
- **DK1 header:** confirm every GPIO in §2 is on a header pin; note the RGB LED (GPIO48 on DevKitM-1) and the BOOT
  button (GPIO0).
- **R300:** UART level, EN pin and polarity, power in dBm settings, the India region (865–867 MHz) and the current
  while reading at 5 V.
- **SP4T:** the truth table, control-logic threshold and switching time. Measure V1/V2 against the reader's TX
  windows with MISC3.
- **TAMPER on GPIO39:** GPIO39 is not an RTC pin, so it cannot wake the S3 from deep sleep (S3 wake inputs are
  0–21). Fine if tamper is only read while awake. Otherwise raise it before the board's schematic gate (M8R.7).
- **Modem:** whether DTR and STATUS on schematic R1 go through LVC1T45 like the UART, and the PWRKEY circuit and
  pulse length. Copy R1 so the driver code is the same.

## 5. Ordering notes (for Shubham)

- **Lead-time items first:** R300 module, SP4T board and A7670C breakout. They come from module sellers (India or
  overseas), and one of each plus a spare R300 is enough. Ask each seller for the datasheet and for the exact
  module marking.
- Use the same card chip as the pilot (Impinj M730/M750 or NXP UCODE 8/9). Ten cards cover the desk tests.
- Everything else is stock from local electronics shops (bucks, PC817, LEDs, buttons, cable, resistors).
- Prices in `parts.csv` are rough desk estimates. "quote" means ask before buying. Record what was bought, with
  price and seller, in `ORDER.md` in this folder when it arrives.

## 6. Where the rig differs from the board

| Board (Rev R) | Rig | Effect on firmware |
|---|---|---|
| LMR16030 + AP2112K, TVS, PTC | Buck modules, the dev board's LDO, fuse | None. Load-dump and cranking tests wait for the board |
| ESP32-S3-MINI-1-N8 on the PCB | Same module on DevKitM-1 | None, apart from the UART0 note in §4 |
| 4 antennas, 4.5 m leads | 1 antenna + 3 loads, 1–2 m lead | Read-range and cabin tests wait for the board and the pilot |
| A7670C module on the PCB | A7670C breakout (+ LS1 if bare) | None if LS1 is used. A pre-shifted 3.3 V breakout skips LS1, with the same logic |
| Door pod on a 4 m cable | LED and button on the desk (POD3 optional) | None |
