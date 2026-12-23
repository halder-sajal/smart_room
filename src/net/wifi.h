#pragma once
#include "esp_err.h"
#include <stdbool.h>

// Station mode. Reconnects forever with backoff. Calls cb on every got-IP / loss.
// esp_netif_init() and the default event loop must already exist.
typedef void (*wifi_state_cb_t)(bool connected);
esp_err_t wifi_start(wifi_state_cb_t cb);
int wifi_rssi(void);
bool wifi_connected(void);
void wifi_ip(char *out, int len);
