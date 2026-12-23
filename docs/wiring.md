# MiniClimate Rev A — firmware wiring reference

ESP32-C3 SuperMini carrier • 35 × 30 mm • 3.3 V GPIO logic

> **Before flashing:** Unplug the carrier's USB-C port (J1) and remove the JP1 shunt. Connect a USB data cable to the **SuperMini's own USB-C port**. J1 is power only. Never power both ports at once.

## GPIO quick reference

Use the **GPIO** column in firmware, not the socket pin number. `J2.1` means pin 1 of the left socket.

| Function | GPIO | Socket | KiCad net | Firmware setting |
|---|---:|---|---|---|
| SHT40 data | 6 | J2.2 | `SDA` | I²C data, open-drain |
| SHT40 clock | 7 | J2.3 | `SCL` | I²C clock, start at 100 kHz |
| IR receive (VS1838B) | 5 | J2.1 | `IR_RX` | Input, idle HIGH, active LOW |
| IR transmit (D1) | 10 | J2.6 | `IR_TX` | Output, idle LOW; 38 kHz bursts, 1/3 duty |
| Green status LED (D2) | 1 | J3.7 | `LED_GREEN` | Output, HIGH = on, LOW = off |
| Yellow status LED (D3) | 0 | J3.8 | `LED_YELLOW` | Output, HIGH = on, LOW = off |

The two status LEDs are independent. Neither is the SuperMini's onboard LED. Use explicit I²C pins instead of board defaults.

## Power and USB

| Mode | J1 on carrier | JP1 | SuperMini USB-C |
|---|---|---|---|
| Normal operation | Regulated 5 V, 1 A adapter | Fitted | Disconnected |
| Flashing or USB serial debugging | Disconnected | Removed | USB data cable to computer |

Disconnect power before moving JP1. JP1 links J1 VBUS to the carrier's 5 V rail; it is **not** an automatic power selector. The SuperMini supplies 3.3 V to the sensor and logic. All grounds are common. Do not apply 5 V directly to an ESP32 GPIO.

## Connector map

**Top view:** component side facing you, USB connectors at the top, IR parts at the bottom. Pin 1 is at the USB end of both SuperMini sockets. Confirm the module's printed power labels before fitting it.

| Pin | J2 — left | J3 — right |
|---:|---|---|
| 1 | GPIO5 — IR RX | 5 V |
| 2 | GPIO6 — SDA | GND |
| 3 | GPIO7 — SCL | 3.3 V |
| 4 | GPIO8 — unused | GPIO4 — unused |
| 5 | GPIO9 — unused | GPIO3 — unused |
| 6 | GPIO10 — IR TX | GPIO2 — unused |
| 7 | GPIO20 / UART RX — unused | GPIO1 — green LED |
| 8 | GPIO21 / UART TX — unused | GPIO0 — yellow LED |

“Unused” means not connected on this carrier. GPIO2, GPIO8 and GPIO9 are boot-strapping pins; leave them alone during startup.

### J4 — SHT40 temperature and humidity

| Pin | Board marking | Connect to |
|---:|---|---|
| 1 | `3V` | VIN at 3.3 V |
| 2 | `G` | GND |
| 3 | `CL` | SCL, GPIO7 |
| 4 | `DA` | SDA, GPIO6 |

J4 runs top to bottom on the right edge. On the specified breakout, sensor face up, the order is **VIN, GND, SCL, SDA** from left to right. The Arduino `Wire.begin` call takes **SDA first**, the reverse of the two signal pins on J4.

- R3 and R4 are 5.1 kΩ pull-ups to 3.3 V. Check for additional pull-ups on the breakout before adding any more.
- Start with the common 7-bit address `0x44`. Confirm it with an I²C scan; the exact address depends on the fitted SHT40 variant.
- With a raw I²C driver, send `0xFD` for a high-precision measurement, wait 10 ms, then read six bytes: temperature MSB, LSB, CRC; humidity MSB, LSB, CRC. Validate each two-byte word separately. A Sensirion SHT4x library can handle this for you.

### J5 and D1 — infrared

- **J5 receiver:** lens facing you, leads down, left to right: **1 OUT, 2 GND, 3 VCC**. R8, C4 and C5 filter the 5 V supply. Q2 translates OUT to 3.3 V, with R9 providing a 33 kΩ pull-up. Use a plain input on GPIO5. The receiver removes the carrier; time the LOW pulses and HIGH gaps, not the 38 kHz carrier itself.
- **D1 emitter:** 5 mm, 940 nm. Pad 1 is cathode (K) to Q1; pad 2 is anode (+) through R5 (220 Ω) to 5 V. GPIO10 drives Q1 through R6 (220 Ω); R7 (33 kΩ) holds the gate low during reset. Send carrier bursts during marks and hold LOW during spaces. Do not leave the emitter continuously on.
- The receiver may see local transmissions. Ignore those frames if necessary. The target remote's protocol and command codes are not defined by the PCB.

### D2 and D3 — indicators

D2 green uses R10 (220 Ω); D3 yellow uses R11 (1 kΩ). Both cathodes go to GND. In the top view above, D2 is the upper LED with its cathode on the left. D3 is the lower LED with its cathode on the right.

## First hardware checks

1. Check that the green LED flashes first, then yellow. Both should end off if the I²C controller started. This does not prove a sensor is present.
2. Scan GPIO6/7 for the sensor, then read temperature and humidity. If missing, check J4 pin order and 3.3 V before changing code.
3. With the transmitter off, press a known 38 kHz remote near J5. Check for active-low pulses on GPIO5.
4. Test GPIO10 with a known command and a separate receiver or target device. Verify that the output returns LOW after the frame.

**Verification:** Socket assignments, component references and net names were checked against the saved KiCad Rev A design.

**Device references:** [Sensirion SHT4x datasheet](https://sensirion.com/media/documents/33FD6951/6A7C10A0/HT_DS_Datasheet_SHT4x_V7.3.pdf) · [VS1838B datasheet](https://elecrow.com/download/Infrared%20receiver%20vs1838b.pdf) · [SuperMini pinout](https://deepbluembedded.com/esp32-c3-pinout-super-mini-datasheet-schematic/)
