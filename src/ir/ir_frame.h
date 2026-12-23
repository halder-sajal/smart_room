#pragma once

#include "ir_types.h"
#include "../config.h"

// RMT durations are in microseconds. A zero duration terminates replay,
// so a zero before the final symbol would silently cut a command short.
// Accept a final RMT end marker and leave the captured timing untouched.
static inline bool ir_frame_valid(const ir_raw_code_t *code, bool learning) {
    if (!code || !code->symbols || !code->count || code->count > CFG_IR_RX_MAX_SYMBOLS)
        return false;
    // A full RX buffer is indistinguishable from a truncated capture.
    if (learning && (code->count < 3 || code->count == CFG_IR_RX_MAX_SYMBOLS))
        return false;
    unsigned total = 0;
    bool mark = false, space = false;
    for (size_t i = 0; i < code->count; ++i) {
        rmt_symbol_word_t word = code->symbols[i];
        if ((!word.duration0 || !word.duration1) && i + 1 != code->count) return false;
        if (!word.duration0 && word.duration1) return false;
        total += word.duration0 + word.duration1;
        mark |= (word.duration0 && word.level0) || (word.duration1 && word.level1);
        space |= (word.duration0 && !word.level0) || (word.duration1 && !word.level1);
    }
    // Leave headroom under the one-second transmitter completion timeout.
    return mark && space && total < 950000 && (!learning || total >= 2000);
}
