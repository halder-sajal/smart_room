#include <stdbool.h>
#include "leds.h"
#include "../config.h"

#include "driver/gpio.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

#define TICK_MS 50

static volatile leds_link_t s_link = LINK_BOOT;
static volatile bool s_learning;
static volatile int s_pulse_ticks, s_error_ticks, s_identify_ticks;

static void leds_task(void *arg) {
    (void)arg;
    for (unsigned t = 0;; ++t) {
        bool green, yellow;
        if (s_identify_ticks > 0) {
            s_identify_ticks--;
            green = (t / 4) % 2;
            yellow = !green;
        } else {
            switch (s_link) {
            case LINK_ONLINE: green = true; break;
            case LINK_MQTT: green = (t / 20) % 2; break;  // 1 s on / 1 s off
            default: green = (t / 3) % 2; break;          // 150 ms on / off
            }
            if (s_error_ticks > 0) {
                s_error_ticks--;
                yellow = (s_error_ticks / 4) % 2;
            } else if (s_pulse_ticks > 0) {
                s_pulse_ticks--;
                yellow = true;
            } else {
                yellow = s_learning;
            }
        }
        gpio_set_level(CFG_LED_GREEN_GPIO, green);
        gpio_set_level(CFG_LED_YELLOW_GPIO, yellow);
        vTaskDelay(pdMS_TO_TICKS(TICK_MS));
    }
}

void leds_init(void) {
    gpio_config_t io = {
        .pin_bit_mask = (1ULL << CFG_LED_GREEN_GPIO) | (1ULL << CFG_LED_YELLOW_GPIO),
        .mode = GPIO_MODE_OUTPUT,
    };
    gpio_set_level(CFG_LED_GREEN_GPIO, 0);
    gpio_set_level(CFG_LED_YELLOW_GPIO, 0);
    gpio_config(&io);
    xTaskCreate(leds_task, "leds", 2048, NULL, 2, NULL);
}

void leds_set_link(leds_link_t state) { s_link = state; }
void leds_set_learning(bool on) { s_learning = on; }
void leds_pulse(void) { s_pulse_ticks = 3; }
void leds_error(void) { s_error_ticks = 24; } // 3 x (200 ms on, 200 ms off)
void leds_identify(void) { s_identify_ticks = 5000 / TICK_MS; }
