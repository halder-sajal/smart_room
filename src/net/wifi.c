#include "wifi.h"
#include "../secrets.h"

#include <stdio.h>
#include <string.h>
#include "esp_wifi.h"
#include "esp_event.h"
#include "esp_netif.h"
#include "esp_log.h"
#include "esp_timer.h"

static const char *TAG = "wifi";
static wifi_state_cb_t s_cb;
static esp_netif_t *s_netif;
static esp_timer_handle_t s_retry_timer;
static unsigned s_backoff_ms = 1000;

static void retry(void *arg) { (void)arg; esp_wifi_connect(); }

static void on_event(void *arg, esp_event_base_t base, int32_t id, void *data) {
    (void)arg;
    if (base == WIFI_EVENT && id == WIFI_EVENT_STA_START) {
        esp_wifi_connect();
    } else if (base == WIFI_EVENT && id == WIFI_EVENT_STA_DISCONNECTED) {
        wifi_event_sta_disconnected_t *d = data;
        ESP_LOGW(TAG, "disconnected (reason %d), retry in %u ms", d->reason, s_backoff_ms);
        if (s_cb) s_cb(false);
        // A pause between attempts avoids tripping WPA3-SAE anti-clogging.
        esp_timer_stop(s_retry_timer); // a repeat event must not fail the restart
        esp_timer_start_once(s_retry_timer, (uint64_t)s_backoff_ms * 1000);
        if (s_backoff_ms < 30000) s_backoff_ms *= 2;
    } else if (base == IP_EVENT && id == IP_EVENT_STA_GOT_IP) {
        ip_event_got_ip_t *e = data;
        ESP_LOGI(TAG, "got IP " IPSTR, IP2STR(&e->ip_info.ip));
        s_backoff_ms = 1000;
        if (s_cb) s_cb(true);
    }
}

esp_err_t wifi_start(wifi_state_cb_t cb) {
    s_cb = cb;
    s_netif = esp_netif_create_default_wifi_sta();
    esp_timer_create_args_t targs = { .callback = retry, .name = "wifi_retry" };
    ESP_ERROR_CHECK(esp_timer_create(&targs, &s_retry_timer));
    wifi_init_config_t cfg = WIFI_INIT_CONFIG_DEFAULT();
    ESP_ERROR_CHECK(esp_wifi_init(&cfg));
    // Credentials are compiled in. Keeping them in RAM avoids a flash write on
    // every boot, which would stall cache-dependent code.
    ESP_ERROR_CHECK(esp_wifi_set_storage(WIFI_STORAGE_RAM));
    ESP_ERROR_CHECK(esp_event_handler_register(WIFI_EVENT, ESP_EVENT_ANY_ID, on_event, NULL));
    ESP_ERROR_CHECK(esp_event_handler_register(IP_EVENT, IP_EVENT_STA_GOT_IP, on_event, NULL));
    wifi_config_t wc = {
        .sta = {
            .ssid = SECRET_WIFI_SSID,
            .password = SECRET_WIFI_PASSWORD,
            .threshold.authmode = WIFI_AUTH_WPA2_PSK,
            .pmf_cfg = { .capable = true, .required = false },
        },
    };
    ESP_ERROR_CHECK(esp_wifi_set_mode(WIFI_MODE_STA));
    ESP_ERROR_CHECK(esp_wifi_set_config(WIFI_IF_STA, &wc));
    ESP_ERROR_CHECK(esp_wifi_start());
    esp_wifi_set_ps(WIFI_PS_NONE); // mains powered; power save caused beacon timeouts on the reference
    ESP_LOGI(TAG, "connecting to \"%s\"", SECRET_WIFI_SSID);
    return ESP_OK;
}

int wifi_rssi(void) {
    wifi_ap_record_t ap;
    return esp_wifi_sta_get_ap_info(&ap) == ESP_OK ? ap.rssi : 0;
}

void wifi_ip(char *out, int len) {
    esp_netif_ip_info_t ip = {0};
    if (s_netif) esp_netif_get_ip_info(s_netif, &ip);
    snprintf(out, len, IPSTR, IP2STR(&ip.ip));
}

bool wifi_connected(void) {
    wifi_ap_record_t ap;
    return esp_wifi_sta_get_ap_info(&ap) == ESP_OK;
}
