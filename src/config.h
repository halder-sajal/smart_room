#pragma once

// MiniClimate Rev A carrier (ESP32-C3 SuperMini). Pins are fixed by the
// assembled PCB, see docs/wiring.md. Do not change them.
#define CFG_I2C_SDA_GPIO 6
#define CFG_I2C_SCL_GPIO 7
#define CFG_IR_RX_GPIO 5
#define CFG_IR_TX_GPIO 10
#define CFG_LED_GREEN_GPIO 1
#define CFG_LED_YELLOW_GPIO 0

#define CFG_FW_VERSION "0.1.0"

// SHT40 on I2C0. R3/R4 are 5.1k external pull-ups.
#define CFG_SHT40_I2C_PORT 0
#define CFG_SHT40_I2C_ADDR 0x44
#define CFG_SHT40_I2C_FREQ_HZ 100000
#define CFG_TELEMETRY_INTERVAL_MS 15000
#define CFG_INFO_INTERVAL_MS (5 * 60 * 1000)

// IR, same timing as the reference project.
#define CFG_IR_CARRIER_HZ 38000
#define CFG_IR_CARRIER_DUTY_PERCENT 33
#define CFG_IR_RX_IDLE_THRESHOLD_US 30000 // gap that ends a frame capture
#define CFG_IR_RX_MAX_SYMBOLS 512
#define CFG_IR_LEARN_MAX_TIMEOUT_MS 30000
#define CFG_IR_SEND_MAX_REPEAT 3

// MQTT. Topic root is "mc/<board_id>", board_id = Wi-Fi STA MAC in hex.
#define CFG_MQTT_TOPIC_ROOT "mc"
#define CFG_MQTT_BUFFER_SIZE 8192
#define CFG_MQTT_KEEPALIVE_S 30
