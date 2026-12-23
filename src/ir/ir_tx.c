#include "ir_tx.h"
#include "../config.h"

#include "driver/rmt_tx.h"
#include "driver/rmt_encoder.h"
#include "soc/soc_caps.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "esp_log.h"

static const char *TAG = "ir_tx";

static rmt_channel_handle_t s_tx_channel = NULL;
static rmt_encoder_handle_t s_copy_encoder = NULL;

esp_err_t ir_tx_init(int gpio_num) {
    if (s_tx_channel) {
        return ESP_OK;
    }

    rmt_tx_channel_config_t tx_chan_config = {
        .clk_src = RMT_CLK_SRC_DEFAULT,
        .resolution_hz = 1000000, // 1 tick = 1us, matches ir_rx's capture resolution
#if SOC_RMT_SUPPORT_DMA
        // The real target (ESP32-S3) supports RMT DMA - using it
        // instead of the no-DMA interrupt-refill path, since a long
        // (220+ symbol) real AC transmission was confirmed hanging
        // (rmt_tx_wait_all_done: "flush timeout", every time) without
        // it.
        .mem_block_symbols = 128,
        .flags.with_dma = true,
#else
        // The secondary ESP32-C3 env's RMT has no DMA support at all
        // (rmt_new_tx_channel fails outright with ESP_ERR_NOT_SUPPORTED
        // if with_dma is set here, confirmed on real C3 hardware) and
        // only 48 words/channel - 96 was sized around that tight limit
        // (2 TX channels sharing it) when the C3 was still the primary
        // target.
        .mem_block_symbols = 96,
        .flags.with_dma = false,
#endif
        .trans_queue_depth = 4,
        .gpio_num = gpio_num,
    };
    esp_err_t err = rmt_new_tx_channel(&tx_chan_config, &s_tx_channel);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "rmt_new_tx_channel failed: %s", esp_err_to_name(err));
        return err;
    }

    // Default polarity (carrier gates on level=1) is correct as long as
    // ir_rx.c's invert_in fix is in place, so level=1 means a real IR
    // mark in captured data, and GPIO high turns the LED on (standard
    // low-side NPN switch: GPIO high -> transistor conducts -> LED on).
    rmt_carrier_config_t carrier_cfg = {
        .frequency_hz = CFG_IR_CARRIER_HZ,
        .duty_cycle = CFG_IR_CARRIER_DUTY_PERCENT / 100.0f,
    };
    err = rmt_apply_carrier(s_tx_channel, &carrier_cfg);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "rmt_apply_carrier failed: %s", esp_err_to_name(err));
        return err;
    }

    // The copy encoder treats its input buffer as raw rmt_symbol_word_t
    // and transmits them verbatim — exactly what we need to replay a
    // previously captured ir_raw_code_t with zero re-encoding.
    rmt_copy_encoder_config_t copy_encoder_config = {};
    err = rmt_new_copy_encoder(&copy_encoder_config, &s_copy_encoder);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "rmt_new_copy_encoder failed: %s", esp_err_to_name(err));
        return err;
    }

    return rmt_enable(s_tx_channel);
}

esp_err_t ir_tx_send(const ir_raw_code_t *code, uint8_t repeat) {
    if (!s_tx_channel) {
        return ESP_ERR_INVALID_STATE;
    }
    if (!code || !code->symbols || code->count == 0) {
        return ESP_ERR_INVALID_ARG;
    }
    if (repeat == 0) {
        repeat = 1;
    }

    rmt_transmit_config_t tx_config = { .loop_count = 0 };

    for (uint8_t i = 0; i < repeat; ++i) {
        esp_err_t err = rmt_transmit(s_tx_channel, s_copy_encoder, code->symbols,
                                      code->count * sizeof(rmt_symbol_word_t), &tx_config);
        if (err != ESP_OK) {
            ESP_LOGE(TAG, "rmt_transmit failed: %s", esp_err_to_name(err));
            return err;
        }
        // ESP-IDF takes milliseconds here. Converting to ticks can time
        // out before a long AC frame has finished at a 100 Hz tick rate.
        err = rmt_tx_wait_all_done(s_tx_channel, 1000);
        if (err != ESP_OK) {
            ESP_LOGW(TAG, "IR transmission incomplete: %s", esp_err_to_name(err));
            // Stop the encoder before the caller releases its symbol buffer.
            // Drain the interrupted transaction before accepting another.
            if (rmt_disable(s_tx_channel) == ESP_OK) {
                if (rmt_tx_wait_all_done(s_tx_channel, 0) != ESP_OK ||
                    rmt_enable(s_tx_channel) != ESP_OK)
                    ESP_LOGE(TAG, "Could not restart IR transmitter");
            }
            return err;
        }
        if (i + 1 < repeat) {
            vTaskDelay(pdMS_TO_TICKS(40)); // inter-frame gap
        }
    }
    return ESP_OK;
}
