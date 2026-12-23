// MiniClimate board firmware: a sensor and IR front end for the Linux
// controller. No control logic and no stored IR codes on the chip.
#include "config.h"
#include "ir/ir_rx.h"
#include "ir/ir_tx.h"
#include "leds/leds.h"
#include "net/link.h"
#include "net/wifi.h"
#include "sensor/sht40.h"

#include "driver/gpio.h"
#include "esp_event.h"
#include "esp_log.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "nvs_flash.h"

static const char *TAG = "main";

static void sensor_task(void *arg) {
    (void)arg;
    bool ready = sht40_init() == ESP_OK;
    int64_t last_info = esp_timer_get_time();
    for (;;) {
        float t = 0, rh = 0;
        esp_err_t err = ready ? sht40_read(&t, &rh) : ESP_ERR_INVALID_STATE;
        if (err != ESP_OK) ESP_LOGW(TAG, "sensor read: %s", esp_err_to_name(err));
        link_publish_telemetry(err == ESP_OK, t, rh);
        if (esp_timer_get_time() - last_info > (int64_t)CFG_INFO_INTERVAL_MS * 1000) {
            link_publish_info();
            last_info = esp_timer_get_time();
        }
        vTaskDelay(pdMS_TO_TICKS(CFG_TELEMETRY_INTERVAL_MS));
    }
}

void app_main(void) {
    // Hold the IR emitter off before anything else runs.
    gpio_reset_pin(CFG_IR_TX_GPIO);
    gpio_set_direction(CFG_IR_TX_GPIO, GPIO_MODE_OUTPUT);
    gpio_set_level(CFG_IR_TX_GPIO, 0);
    leds_init();

    esp_err_t err = nvs_flash_init();
    if (err == ESP_ERR_NVS_NO_FREE_PAGES || err == ESP_ERR_NVS_NEW_VERSION_FOUND) {
        ESP_ERROR_CHECK(nvs_flash_erase());
        err = nvs_flash_init();
    }
    ESP_ERROR_CHECK(err);
    ESP_ERROR_CHECK(esp_event_loop_create_default());

    if (ir_rx_init(CFG_IR_RX_GPIO) != ESP_OK) leds_error();
    if (ir_tx_init(CFG_IR_TX_GPIO) != ESP_OK) leds_error();

    ESP_ERROR_CHECK(link_start());
    leds_set_link(LINK_WIFI);
    wifi_start(link_wifi_changed);
    xTaskCreate(sensor_task, "sensor", 3072, NULL, 4, NULL);
}
