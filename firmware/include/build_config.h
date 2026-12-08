// Build-time constants. Runtime behaviour comes from the cloud config (docs/13 §6); pins from board_pins.h.
#pragma once
#ifndef FW_VERSION
#define FW_VERSION "0.0.0-dev"
#endif
#define PROTOCOL_MAJOR 1
#define UNIT_ID_PREFIX "SB-"          // + last 3 bytes of the factory MAC, hex (docs/13 §1)
#define MAX_ROSTER 128                // students per unit across its routes (docs/14 §5)
#define JOURNAL_RECORD_MAX 512        // bytes per journal entry (positions/events; photos go to /p/)
// ArduinoJson arena for one config.v1 (sf::Arena, in PSRAM): the largest config the server may send (16 routes × 64
// stops + 128 cards, ~37 KB of JSON) takes ~116 KB on the 64-bit host test, less with the ESP32's 32-bit slots.
#define CONFIG_ARENA_BYTES (128 * 1024)
