#include "sht40.h"
#include "../config.h"

#include "driver/i2c_master.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "esp_log.h"

static const char *TAG = "sht40";
static i2c_master_bus_handle_t s_bus;
static i2c_master_dev_handle_t s_dev;

// Sensirion CRC-8: polynomial 0x31, init 0xFF.
static uint8_t crc8(const uint8_t *data, int len) {
    uint8_t crc = 0xFF;
    for (int i = 0; i < len; ++i) {
        crc ^= data[i];
        for (int b = 0; b < 8; ++b) crc = (crc & 0x80) ? (crc << 1) ^ 0x31 : crc << 1;
    }
    return crc;
}

esp_err_t sht40_init(void) {
    i2c_master_bus_config_t bus_config = {
        .clk_source = I2C_CLK_SRC_DEFAULT,
        .i2c_port = CFG_SHT40_I2C_PORT,
        .sda_io_num = CFG_I2C_SDA_GPIO,
        .scl_io_num = CFG_I2C_SCL_GPIO,
        .glitch_ignore_cnt = 7,
        .flags.enable_internal_pullup = false, // R3/R4 on the carrier
    };
    esp_err_t err = i2c_new_master_bus(&bus_config, &s_bus);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "i2c bus: %s", esp_err_to_name(err));
        return err;
    }
    err = i2c_master_probe(s_bus, CFG_SHT40_I2C_ADDR, 100);
    if (err != ESP_OK) ESP_LOGW(TAG, "no reply at 0x%02x: %s", CFG_SHT40_I2C_ADDR, esp_err_to_name(err));
    i2c_device_config_t dev_config = {
        .dev_addr_length = I2C_ADDR_BIT_LEN_7,
        .device_address = CFG_SHT40_I2C_ADDR,
        .scl_speed_hz = CFG_SHT40_I2C_FREQ_HZ,
    };
    return i2c_master_bus_add_device(s_bus, &dev_config, &s_dev);
}

void sht40_recover(void) {
    // Clock out a slave that is holding SDA low after a glitch or brown-out.
    if (s_bus && i2c_master_bus_reset(s_bus) == ESP_OK) ESP_LOGW(TAG, "bus reset");
}

esp_err_t sht40_read(float *temp_c, float *humidity_pct) {
    if (!s_dev) return ESP_ERR_INVALID_STATE;
    uint8_t cmd = 0xFD, d[6];
    esp_err_t err = i2c_master_transmit(s_dev, &cmd, 1, 100);
    if (err != ESP_OK) return err;
    // Max conversion time is 8.3 ms. At a 100 Hz tick, vTaskDelay(1 tick) can
    // return almost at once, so wait one extra tick: 10-20 ms in practice.
    vTaskDelay(pdMS_TO_TICKS(10) + 1);
    err = i2c_master_receive(s_dev, d, sizeof(d), 100);
    if (err != ESP_OK) return err;
    if (crc8(d, 2) != d[2] || crc8(d + 3, 2) != d[5]) return ESP_ERR_INVALID_CRC;
    uint16_t raw_t = (d[0] << 8) | d[1], raw_rh = (d[3] << 8) | d[4];
    *temp_c = -45.0f + 175.0f * raw_t / 65535.0f;
    float rh = -6.0f + 125.0f * raw_rh / 65535.0f;
    *humidity_pct = rh < 0 ? 0 : rh > 100 ? 100 : rh;
    return ESP_OK;
}
