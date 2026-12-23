#include "link.h"
#include "b64.h"
#include "wifi.h"
#include "../config.h"
#include "../secrets.h"
#include "../ir/ir_frame.h"
#include "../ir/ir_rx.h"
#include "../ir/ir_tx.h"
#include "../leds/leds.h"

#include <stdio.h>
#include <string.h>
#include "cJSON.h"
#include "esp_log.h"
#include "esp_mac.h"
#include "esp_system.h"
#include "esp_heap_caps.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/task.h"
#include "mqtt_client.h"

static const char *TAG = "link";

#define ID_LEN 40
#define SEEN_IDS 8
#define FRAME_BYTES (CFG_IR_RX_MAX_SYMBOLS * sizeof(rmt_symbol_word_t))
#define FRAME_B64 ((FRAME_BYTES + 2) / 3 * 4 + 1)

typedef enum { JOB_LEARN, JOB_SEND, JOB_IDENTIFY } job_type_t;

// A queued job older than this is dropped: the controller has already timed
// out (5 s for a send) and treats the result as unknown. Sending it late would
// toggle an appliance behind the controller's back.
#define JOB_MAX_AGE_US (3 * 1000 * 1000)

typedef struct {
    job_type_t type;
    char id[ID_LEN];
    int64_t queued_us;
    uint32_t timeout_ms;
    uint8_t repeat;
    ir_raw_code_t code;
} job_t;

static esp_mqtt_client_handle_t s_client;
static QueueHandle_t s_jobs;
static volatile bool s_online, s_started;
static char s_board_id[13];
static char s_root[32];
static char s_seen[SEEN_IDS][ID_LEN];
static unsigned s_seen_next;

static void topic(char *out, size_t len, const char *leaf) {
    snprintf(out, len, "%s/%s", s_root, leaf);
}

static void publish(const char *leaf, const char *payload, int qos, bool retain) {
    char t[64];
    topic(t, sizeof(t), leaf);
    // enqueue keeps QoS 1 results in the outbox across a reconnect.
    if (qos > 0)
        esp_mqtt_client_enqueue(s_client, t, payload, 0, qos, retain, true);
    else if (s_online)
        esp_mqtt_client_publish(s_client, t, payload, 0, 0, retain);
}

static void publish_json(const char *leaf, cJSON *obj, int qos, bool retain) {
    char *s = cJSON_PrintUnformatted(obj);
    if (s) publish(leaf, s, qos, retain);
    cJSON_free(s);
    cJSON_Delete(obj);
}

static void reply(const char *leaf, const char *id, const char *err) {
    cJSON *o = cJSON_CreateObject();
    cJSON_AddStringToObject(o, "id", id);
    cJSON_AddBoolToObject(o, "ok", err == NULL);
    if (err) cJSON_AddStringToObject(o, "err", err);
    publish_json(leaf, o, 1, false);
}

// QoS 1 may redeliver a command. Remember recent ids and drop repeats.
static bool seen_before(const char *id) {
    for (unsigned i = 0; i < SEEN_IDS; ++i)
        if (!strcmp(s_seen[i], id)) return true;
    strlcpy(s_seen[s_seen_next], id, ID_LEN);
    s_seen_next = (s_seen_next + 1) % SEEN_IDS;
    return false;
}

static void do_learn(job_t *job) {
    ESP_LOGI(TAG, "learn %s (%lu ms)", job->id, (unsigned long)job->timeout_ms);
    leds_set_learning(true);
    ir_raw_code_t code = {0};
    esp_err_t err = ir_rx_capture(job->timeout_ms, &code);
    leds_set_learning(false);
    if (err == ESP_OK && !ir_frame_valid(&code, true)) err = ESP_ERR_INVALID_SIZE;
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "learn failed: %s", esp_err_to_name(err));
        ir_raw_code_free(&code);
        leds_error();
        reply("evt/learned", job->id, err == ESP_ERR_TIMEOUT ? "timeout" : "bad_frame");
        return;
    }
    char *b64 = malloc(FRAME_B64);
    if (!b64 || b64_encode((const uint8_t *)code.symbols, code.count * sizeof(rmt_symbol_word_t),
                           b64, FRAME_B64) < 0) {
        free(b64);
        ir_raw_code_free(&code);
        reply("evt/learned", job->id, "no_mem");
        return;
    }
    cJSON *o = cJSON_CreateObject();
    cJSON_AddStringToObject(o, "id", job->id);
    cJSON_AddBoolToObject(o, "ok", true);
    cJSON_AddNumberToObject(o, "carrier", code.carrier_hz);
    cJSON_AddNumberToObject(o, "n", code.count);
    cJSON_AddStringToObject(o, "symbols", b64);
    publish_json("evt/learned", o, 1, false);
    ESP_LOGI(TAG, "learned %u symbols", (unsigned)code.count);
    free(b64);
    ir_raw_code_free(&code);
    leds_pulse();
}

static void do_send(job_t *job) {
    esp_err_t err = ir_tx_send(&job->code, job->repeat);
    unsigned n = job->code.count;
    ir_raw_code_free(&job->code);
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "send failed: %s", esp_err_to_name(err));
        leds_error();
        reply("evt/ack", job->id, "tx_failed");
        return;
    }
    ESP_LOGI(TAG, "sent %s (%u symbols x%u)", job->id, n, job->repeat);
    leds_pulse();
    reply("evt/ack", job->id, NULL);
}

static void worker(void *arg) {
    (void)arg;
    job_t *job;
    for (;;) {
        if (xQueueReceive(s_jobs, &job, portMAX_DELAY) != pdTRUE) continue;
        if (job->type != JOB_IDENTIFY && esp_timer_get_time() - job->queued_us > JOB_MAX_AGE_US) {
            ESP_LOGW(TAG, "dropped stale %s job %s", job->type == JOB_SEND ? "send" : "learn", job->id);
            if (job->type == JOB_SEND) ir_raw_code_free(&job->code);
            reply(job->type == JOB_LEARN ? "evt/learned" : "evt/ack", job->id, "expired");
            free(job);
            continue;
        }
        switch (job->type) {
        case JOB_LEARN: do_learn(job); break;
        case JOB_SEND: do_send(job); break;
        case JOB_IDENTIFY: leds_identify(); reply("evt/ack", job->id, NULL); break;
        }
        free(job);
    }
}

// Parse a command into a job. Return an error string for the reply, or NULL.
static const char *parse(const char *leaf, cJSON *msg, job_t *job) {
    if (!strcmp(leaf, "identify")) {
        job->type = JOB_IDENTIFY;
        return NULL;
    }
    if (!strcmp(leaf, "learn")) {
        cJSON *t = cJSON_GetObjectItem(msg, "timeout_ms");
        double ms = cJSON_IsNumber(t) ? t->valuedouble : 10000;
        if (ms < 1000) ms = 1000;
        if (ms > CFG_IR_LEARN_MAX_TIMEOUT_MS) ms = CFG_IR_LEARN_MAX_TIMEOUT_MS;
        job->type = JOB_LEARN;
        job->timeout_ms = (uint32_t)ms;
        return NULL;
    }
    if (!strcmp(leaf, "send")) {
        cJSON *s = cJSON_GetObjectItem(msg, "symbols");
        cJSON *r = cJSON_GetObjectItem(msg, "repeat");
        if (!cJSON_IsString(s)) return "bad_request";
        size_t len = strlen(s->valuestring);
        if (len > FRAME_B64) return "too_long";
        uint8_t *raw = malloc(FRAME_BYTES);
        if (!raw) return "no_mem";
        int n = b64_decode(s->valuestring, len, raw, FRAME_BYTES);
        if (n <= 0 || n % sizeof(rmt_symbol_word_t)) {
            free(raw);
            return "bad_frame";
        }
        job->type = JOB_SEND;
        job->code.symbols = (rmt_symbol_word_t *)raw;
        job->code.count = n / sizeof(rmt_symbol_word_t);
        job->code.carrier_hz = CFG_IR_CARRIER_HZ;
        int repeat = cJSON_IsNumber(r) ? r->valueint : 1;
        job->repeat = repeat < 1 ? 1 : repeat > CFG_IR_SEND_MAX_REPEAT ? CFG_IR_SEND_MAX_REPEAT : repeat;
        if (!ir_frame_valid(&job->code, false)) {
            ir_raw_code_free(&job->code);
            return "bad_frame";
        }
        return NULL;
    }
    return "unknown_command";
}

// cJSON parses recursively, up to 1000 levels deep, on the 6 KB MQTT task
// stack. Every command is a flat object, so refuse anything nested deeper
// than a few levels before parsing: "[[[[..." would otherwise overflow it.
#define MAX_JSON_DEPTH 4
static bool shallow_json(const char *s, int n) {
    int depth = 0;
    bool in_str = false, esc = false;
    for (int i = 0; i < n; ++i) {
        char c = s[i];
        if (in_str) {
            if (esc) esc = false;
            else if (c == '\\') esc = true;
            else if (c == '"') in_str = false;
        } else if (c == '"') {
            in_str = true;
        } else if (c == '{' || c == '[') {
            if (++depth > MAX_JSON_DEPTH) return false;
        } else if (c == '}' || c == ']') {
            if (--depth < 0) return false; // a closer with nothing open
        }
    }
    return true;
}

static void on_command(const char *t, int tlen, const char *data, int dlen) {
    char cmd_prefix[48];
    int plen = snprintf(cmd_prefix, sizeof(cmd_prefix), "%s/cmd/", s_root);
    if (tlen <= plen || tlen - plen >= 16 || strncmp(t, cmd_prefix, plen)) return;
    char leaf[16];
    memcpy(leaf, t + plen, tlen - plen);
    leaf[tlen - plen] = 0;

    if (!shallow_json(data, dlen)) {
        ESP_LOGW(TAG, "cmd/%s nested too deep, ignored", leaf);
        return;
    }
    cJSON *msg = cJSON_ParseWithLength(data, dlen);
    cJSON *id = cJSON_GetObjectItem(msg, "id");
    if (!cJSON_IsString(id) || strlen(id->valuestring) >= ID_LEN) {
        ESP_LOGW(TAG, "cmd/%s without a valid id", leaf);
        cJSON_Delete(msg);
        return;
    }
    if (seen_before(id->valuestring)) {
        cJSON_Delete(msg);
        return;
    }
    job_t *job = calloc(1, sizeof(*job));
    const char *err = job ? parse(leaf, msg, job) : "no_mem";
    const char *evt = !strcmp(leaf, "learn") ? "evt/learned" : "evt/ack";
    if (!err) {
        strlcpy(job->id, id->valuestring, ID_LEN);
        job->queued_us = esp_timer_get_time();
        if (xQueueSend(s_jobs, &job, 0) != pdTRUE) {
            if (job->type == JOB_SEND) ir_raw_code_free(&job->code);
            err = "busy";
        } else {
            job = NULL;
        }
    }
    if (err) {
        ESP_LOGW(TAG, "cmd/%s rejected: %s", leaf, err);
        reply(evt, id->valuestring, err);
    }
    free(job);
    cJSON_Delete(msg);
}

static void on_mqtt(void *arg, esp_event_base_t base, int32_t id, void *data) {
    (void)arg;
    (void)base;
    esp_mqtt_event_handle_t e = data;
    char t[64];
    switch ((esp_mqtt_event_id_t)id) {
    case MQTT_EVENT_CONNECTED:
        ESP_LOGI(TAG, "connected as %s", s_board_id);
        s_online = true;
        topic(t, sizeof(t), "cmd/#");
        esp_mqtt_client_subscribe(s_client, t, 1);
        topic(t, sizeof(t), "status");
        esp_mqtt_client_publish(s_client, t, "online", 0, 1, true);
        link_publish_info();
        leds_set_link(LINK_ONLINE);
        break;
    case MQTT_EVENT_DISCONNECTED:
        if (s_online) ESP_LOGW(TAG, "broker disconnected");
        s_online = false;
        // After a Wi-Fi drop, keep showing the Wi-Fi state, not the broker state.
        leds_set_link(wifi_connected() ? LINK_MQTT : LINK_WIFI);
        break;
    case MQTT_EVENT_DATA:
        // Commands are far below the buffer size, so a fragment is malformed.
        if (e->current_data_offset == 0 && e->data_len == e->total_data_len)
            on_command(e->topic, e->topic_len, e->data, e->data_len);
        break;
    case MQTT_EVENT_ERROR:
        if (e->error_handle->error_type == MQTT_ERROR_TYPE_CONNECTION_REFUSED)
            ESP_LOGE(TAG, "broker refused connection (code %d): check user/password",
                     e->error_handle->connect_return_code);
        else if (e->error_handle->error_type == MQTT_ERROR_TYPE_TCP_TRANSPORT)
            ESP_LOGW(TAG, "broker unreachable (errno %d)", e->error_handle->esp_transport_sock_errno);
        else
            ESP_LOGW(TAG, "mqtt error type %d", e->error_handle->error_type);
        break;
    default:
        break;
    }
}

esp_err_t link_start(void) {
    uint8_t mac[6];
    ESP_ERROR_CHECK(esp_read_mac(mac, ESP_MAC_WIFI_STA));
    snprintf(s_board_id, sizeof(s_board_id), "%02x%02x%02x%02x%02x%02x",
             mac[0], mac[1], mac[2], mac[3], mac[4], mac[5]);
    snprintf(s_root, sizeof(s_root), "%s/%s", CFG_MQTT_TOPIC_ROOT, s_board_id);
    static char lwt_topic[48];
    snprintf(lwt_topic, sizeof(lwt_topic), "%s/status", s_root);

    s_jobs = xQueueCreate(2, sizeof(job_t *));
    if (!s_jobs) return ESP_ERR_NO_MEM;

    esp_mqtt_client_config_t cfg = {
        .broker.address.uri = SECRET_MQTT_URI,
        .credentials = {
            .username = SECRET_MQTT_USER,
            .client_id = s_board_id,
            .authentication.password = SECRET_MQTT_PASSWORD,
        },
        .session = {
            .keepalive = CFG_MQTT_KEEPALIVE_S,
            .last_will = { .topic = lwt_topic, .msg = "offline", .qos = 1, .retain = true },
        },
        .buffer = { .size = CFG_MQTT_BUFFER_SIZE, .out_size = CFG_MQTT_BUFFER_SIZE },
        .network.reconnect_timeout_ms = 5000,
    };
    s_client = esp_mqtt_client_init(&cfg);
    if (!s_client) return ESP_FAIL;
    esp_mqtt_client_register_event(s_client, ESP_EVENT_ANY_ID, on_mqtt, NULL);
    xTaskCreate(worker, "ir_worker", 4096, NULL, 5, NULL);
    ESP_LOGI(TAG, "board id %s", s_board_id);
    return ESP_OK;
}

void link_wifi_changed(bool connected) {
    if (connected) {
        leds_set_link(LINK_MQTT);
        if (!s_started) {
            s_started = esp_mqtt_client_start(s_client) == ESP_OK;
        } else {
            esp_mqtt_client_reconnect(s_client);
        }
    } else {
        leds_set_link(LINK_WIFI);
    }
}

bool link_online(void) { return s_online; }

const char *link_reset_reason(void) {
    switch (esp_reset_reason()) {
    case ESP_RST_POWERON: return "power_on";
    case ESP_RST_SW: return "software";
    case ESP_RST_PANIC: return "panic";
    case ESP_RST_INT_WDT: return "int_wdt";
    case ESP_RST_TASK_WDT: return "task_wdt";
    case ESP_RST_WDT: return "wdt";
    case ESP_RST_BROWNOUT: return "brownout";
    case ESP_RST_USB: return "usb";
    case ESP_RST_JTAG: return "jtag";
    case ESP_RST_DEEPSLEEP: return "deep_sleep";
    case ESP_RST_EXT: return "external";
    default: return "other";
    }
}
const char *link_board_id(void) { return s_board_id; }

void link_publish_telemetry(bool ok, float temp_c, float humidity_pct) {
    if (!s_online) return;
    char buf[96];
    if (ok)
        snprintf(buf, sizeof(buf), "{\"ok\":true,\"t\":%.2f,\"rh\":%.1f,\"up\":%lld}", temp_c,
                 humidity_pct, esp_timer_get_time() / 1000000);
    else
        snprintf(buf, sizeof(buf), "{\"ok\":false,\"up\":%lld}", esp_timer_get_time() / 1000000);
    publish("telemetry", buf, 0, false);
}

// Least free stack a task has ever had, in bytes (ESP-IDF counts stack in
// bytes). -1 if the task is not running. Reported so real boards show how
// close each task has come to overflowing.
static long stack_left(const char *task) {
    TaskHandle_t h = xTaskGetHandle(task);
    return h ? (long)uxTaskGetStackHighWaterMark(h) : -1;
}

void link_publish_info(void) {
    char ip[16], buf[320];
    wifi_ip(ip, sizeof(ip));
    int n = snprintf(buf, sizeof(buf),
             "{\"fw\":\"%s\",\"ip\":\"%s\",\"rssi\":%d,\"sensor\":\"sht40\",\"heap\":%lu,"
             "\"min_heap\":%lu,\"max_block\":%lu,\"reset\":\"%s\",\"up\":%lld,"
             "\"stack\":{\"ir\":%ld,\"sensor\":%ld,\"mqtt\":%ld,\"event\":%ld,\"leds\":%ld}}",
             CFG_FW_VERSION, ip, wifi_rssi(), (unsigned long)esp_get_free_heap_size(),
             (unsigned long)esp_get_minimum_free_heap_size(),
             (unsigned long)heap_caps_get_largest_free_block(MALLOC_CAP_8BIT), link_reset_reason(),
             esp_timer_get_time() / 1000000, stack_left("ir_worker"), stack_left("sensor"),
             stack_left("mqtt_task"), stack_left("sys_evt"), stack_left("leds"));
    if (n < 0 || n >= (int)sizeof(buf)) return; // never publish cut-off JSON
    char t[64];
    topic(t, sizeof(t), "info");
    if (s_online) esp_mqtt_client_publish(s_client, t, buf, 0, 1, true);
}
