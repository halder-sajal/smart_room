#pragma once

#include "esp_err.h"
#include "ir_types.h"
#include <stdint.h>

// Initializes the IR receiver (VS1838B-style demodulated digital input) on
// the given GPIO. Safe to call once at startup.
esp_err_t ir_rx_init(int gpio_num);

// Blocks (up to timeout_ms) for one IR frame — i.e. a single remote button
// press. On ESP_OK, out->symbols is heap-allocated and must be freed with
// ir_raw_code_free() when done. Returns ESP_ERR_TIMEOUT if nothing arrived.
esp_err_t ir_rx_capture(uint32_t timeout_ms, ir_raw_code_t *out);
