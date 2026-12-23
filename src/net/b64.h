#pragma once
#include <stddef.h>
#include <stdint.h>

// Standard base64 with padding. Return the output length, or -1 on error.
int b64_encode(const uint8_t *in, size_t len, char *out, size_t out_size);
int b64_decode(const char *in, size_t len, uint8_t *out, size_t out_size);
