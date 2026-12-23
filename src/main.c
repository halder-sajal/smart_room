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
#include "esp_netif.h"
#include "nvs_flash.h"

static const char *TAG = "main";

static void sensor_task(void *arg) {
    (void)arg;
    bool ready = sht40_init() == ESP_OK;
    if (!ready) ESP_LOGE(TAG, "SHT40 bus init failed; telemetry will report ok:false");
    int64_t last_info = esp_timer_get_time();
    unsigned failures = 0;
    TickType_t wake = xTaskGetTickCount();
    for (;;) {
        float t = 0, rh = 0;
        esp_err_t err = ready ? sht40_read(&t, &rh) : ESP_ERR_INVALID_STATE;
        if (err == ESP_OK) {
            if (failures) ESP_LOGI(TAG, "sensor recovered after %u failed reads", failures);
            failures = 0;
        } else {
            // Log the first failure and then every 20th (5 min), not every 15 s.
            if (failures % 20 == 0) ESP_LOGW(TAG, "sensor read: %s", esp_err_to_name(err));
            if (ready && ++failures % 4 == 0) sht40_recover();
            leds_error();
        }
        link_publish_telemetry(err == ESP_OK, t, rh);
        if (esp_timer_get_time() - last_info > (int64_t)CFG_INFO_INTERVAL_MS * 1000) {
            link_publish_info();
            last_info = esp_timer_get_time();
        }
        vTaskDelayUntil(&wake, pdMS_TO_TICKS(CFG_TELEMETRY_INTERVAL_MS)); // steady 15 s, no drift
    }
}

void app_main(void) {
    // Hold the IR emitter off before anything else runs. Latch LOW before
    // enabling the output, so the pin never drives high; R7 holds the gate low
    // until here. No pull-ups (gpio_reset_pin would enable one).
    gpio_set_level(CFG_IR_TX_GPIO, 0);
    gpio_config_t tx = { .pin_bit_mask = 1ULL << CFG_IR_TX_GPIO, .mode = GPIO_MODE_OUTPUT };
    gpio_config(&tx);
    leds_init();
    ESP_LOGI(TAG, "MiniClimate fw %s, reset reason: %s", CFG_FW_VERSION, link_reset_reason());

    esp_err_t err = nvs_flash_init();
    if (err == ESP_ERR_NVS_NO_FREE_PAGES || err == ESP_ERR_NVS_NEW_VERSION_FOUND) {
        ESP_ERROR_CHECK(nvs_flash_erase());
        err = nvs_flash_init();
    }
    ESP_ERROR_CHECK(err);
    ESP_ERROR_CHECK(esp_netif_init());
    ESP_ERROR_CHECK(esp_event_loop_create_default());

    // IR failures are not fatal: the board still reports telemetry, and every
    // learn/send then replies with an error the controller shows.
    if (ir_rx_init(CFG_IR_RX_GPIO) != ESP_OK) ESP_LOGE(TAG, "IR receiver unavailable");
    if (ir_tx_init(CFG_IR_TX_GPIO) != ESP_OK) ESP_LOGE(TAG, "IR transmitter unavailable");

    // The MQTT client must exist before Wi-Fi can report an IP.
    ESP_ERROR_CHECK(link_start());
    leds_set_link(LINK_WIFI);
    ESP_ERROR_CHECK(wifi_start(link_wifi_changed));
    xTaskCreate(sensor_task, "sensor", 4096, NULL, 4, NULL);
}
