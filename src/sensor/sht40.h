#pragma once
#include "esp_err.h"

esp_err_t sht40_init(void);
// High-precision measurement. Both CRCs are checked.
esp_err_t sht40_read(float *temp_c, float *humidity_pct);
// Reset the I2C bus after repeated read failures.
void sht40_recover(void);
