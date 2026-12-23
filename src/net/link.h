#pragma once
#include "esp_err.h"
#include <stdbool.h>

// MQTT link to the controller. Topics live under mc/<board_id>/ (docs/mqtt.md).
esp_err_t link_start(void);
// Wi-Fi state changes, forwarded from wifi.c.
void link_wifi_changed(bool connected);
bool link_online(void);
void link_publish_telemetry(bool ok, float temp_c, float humidity_pct);
void link_publish_info(void);
const char *link_board_id(void);
const char *link_reset_reason(void);
