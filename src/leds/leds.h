#pragma once
#include <stdbool.h>

// Green = connection state. Yellow = activity. HIGH = on.
typedef enum {
    LINK_BOOT,       // fast blink
    LINK_WIFI,       // fast blink
    LINK_MQTT,       // slow blink: Wi-Fi up, broker not yet
    LINK_ONLINE,     // solid
} leds_link_t;

void leds_init(void);
void leds_set_link(leds_link_t state);
void leds_set_learning(bool on); // yellow solid while waiting for a remote
void leds_pulse(void);           // short yellow flash (IR sent / captured)
void leds_error(void);           // three yellow blinks
void leds_identify(void);        // both LEDs alternate for ~5 s
