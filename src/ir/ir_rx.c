#include "ir_rx.h"
#include "../config.h"

#include "driver/rmt_rx.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "esp_log.h"

#include <stdlib.h>
#include <string.h>

static const char *TAG = "ir_rx";

static rmt_channel_handle_t s_rx_channel = NULL;
static QueueHandle_t s_rx_queue = NULL;
static rmt_symbol_word_t s_rx_buf[CFG_IR_RX_MAX_SYMBOLS];

static bool IRAM_ATTR rx_done_cb(rmt_channel_handle_t channel,
                                  const rmt_rx_done_event_data_t *edata,
                                  void *user_ctx) {
    QueueHandle_t queue = (QueueHandle_t)user_ctx;
    BaseType_t high_task_wakeup = pdFALSE;
    xQueueSendFromISR(queue, edata, &high_task_wakeup);
    return high_task_wakeup == pdTRUE;
}

esp_err_t ir_rx_init(int gpio_num) {
    if (s_rx_channel) {
        return ESP_OK;
    }

    s_rx_queue = xQueueCreate(1, sizeof(rmt_rx_done_event_data_t));
    if (!s_rx_queue) {
        return ESP_ERR_NO_MEM;
    }

    rmt_rx_channel_config_t rx_chan_config = {
        .clk_src = RMT_CLK_SRC_DEFAULT,
        .resolution_hz = 1000000, // 1 tick = 1us
        // 96 was sized around the original ESP32-C3's tight RMT limit
        // (2 RX-capable channels, 48 words each - 128 asked for 3 and
        // failed outright on every boot). Not the real target's
        // constraint anymore, but RX's interrupt-refill path has been
        // capturing full real AC signals (220+ symbols) correctly, so
        // unlike TX this one isn't broken - left as-is rather than
        // changing something that already works.
        .mem_block_symbols = 96,
        .gpio_num = gpio_num,
        // The VS1838B is active-low (output pulls to 0 during an actual
        // IR carrier burst, idle high) - without this, every captured
        // symbol's mark/space is backwards relative to the real signal,
        // which TX then replays exactly as backwards (confirmed on real
        // hardware: LED visibly blinks but the AC never responds).
        .flags.invert_in = true,
    };
    esp_err_t err = rmt_new_rx_channel(&rx_chan_config, &s_rx_channel);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "rmt_new_rx_channel failed: %s", esp_err_to_name(err));
        return err;
    }

    rmt_rx_event_callbacks_t cbs = { .on_recv_done = rx_done_cb };
    err = rmt_rx_register_event_callbacks(s_rx_channel, &cbs, s_rx_queue);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "rmt_rx_register_event_callbacks failed: %s", esp_err_to_name(err));
        return err;
    }

    return rmt_enable(s_rx_channel);
}

esp_err_t ir_rx_capture(uint32_t timeout_ms, ir_raw_code_t *out) {
    if (!s_rx_channel) {
        return ESP_ERR_INVALID_STATE;
    }

    // Drop any stale completion event left behind by a previous capture
    // that timed out right as a late signal finally completed — rare,
    // but cheap to guard against so it can't be misread as this call's
    // result.
    xQueueReset(s_rx_queue);

    // signal_range_max_ns is the inter-symbol gap that ends a capture —
    // i.e. how long of a "silence" means the button press is over.
    rmt_receive_config_t receive_config = {
        .signal_range_min_ns = 1000,
        .signal_range_max_ns = (uint32_t)CFG_IR_RX_IDLE_THRESHOLD_US * 1000,
    };

    esp_err_t err = rmt_receive(s_rx_channel, s_rx_buf, sizeof(s_rx_buf), &receive_config);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "rmt_receive failed: %s", esp_err_to_name(err));
        return err;
    }

    rmt_rx_done_event_data_t event;
    if (xQueueReceive(s_rx_queue, &event, pdMS_TO_TICKS(timeout_ms)) != pdTRUE) {
        // Nothing arrived before our software timeout, but the RMT
        // channel only returns to its idle/enabled state from its own
        // done-interrupt (see the IDF rx driver) — which never fires if
        // no signal ever started. Left alone, the channel stays wedged
        // in its "running" state forever, and every future learn call
        // would fail immediately with ESP_ERR_INVALID_STATE. Force it
        // back to idle so the next capture attempt actually works.
        esp_err_t reset_err = rmt_disable(s_rx_channel);
        if (reset_err == ESP_OK) {
            reset_err = rmt_enable(s_rx_channel);
        }
        if (reset_err != ESP_OK) {
            ESP_LOGE(TAG, "failed to reset rx channel after timeout: %s", esp_err_to_name(reset_err));
        }
        return ESP_ERR_TIMEOUT;
    }

    if (event.num_symbols == 0) {
        return ESP_ERR_INVALID_SIZE;
    }

    rmt_symbol_word_t *copy = malloc(sizeof(rmt_symbol_word_t) * event.num_symbols);
    if (!copy) {
        return ESP_ERR_NO_MEM;
    }
    memcpy(copy, event.received_symbols, sizeof(rmt_symbol_word_t) * event.num_symbols);

    out->symbols = copy;
    out->count = event.num_symbols;
    out->carrier_hz = CFG_IR_CARRIER_HZ;
    return ESP_OK;
}
