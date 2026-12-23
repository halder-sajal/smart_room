#pragma once

#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include "driver/rmt_types.h"

// Raw RMT mark/space symbols (1 tick = 1 us) as captured off the receiver.
// No protocol decoding: the controller stores and replays these verbatim.
typedef struct {
    rmt_symbol_word_t *symbols; // heap-allocated, owned by this struct
    size_t count;
    uint32_t carrier_hz;
} ir_raw_code_t;

static inline void ir_raw_code_free(ir_raw_code_t *code) {
    free(code->symbols);
    code->symbols = NULL;
    code->count = 0;
}
