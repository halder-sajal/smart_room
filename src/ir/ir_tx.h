#pragma once

#include "esp_err.h"
#include "ir_types.h"
#include <stdint.h>

// Initializes the IR transmitter (940nm LED through a transistor) on the
// given GPIO, with the 38kHz-class carrier configured in config.h.
esp_err_t ir_tx_init(int gpio_num);

// Transmits code, repeating it `repeat` times (repeat=0 is treated as 1)
// with a short inter-frame gap between repeats. Blocks until sent.
esp_err_t ir_tx_send(const ir_raw_code_t *code, uint8_t repeat);
