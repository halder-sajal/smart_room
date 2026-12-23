FILE(GLOB_RECURSE app_sources ${CMAKE_SOURCE_DIR}/src/*.c)

idf_component_register(
    SRCS ${app_sources}
    INCLUDE_DIRS "."
    PRIV_REQUIRES nvs_flash esp_event esp_driver_gpio esp_driver_rmt esp_driver_i2c
                  esp_wifi esp_netif esp_timer
)
