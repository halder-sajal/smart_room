#include "b64.h"

static const char A[] = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

int b64_encode(const uint8_t *in, size_t len, char *out, size_t out_size) {
    size_t need = (len + 2) / 3 * 4;
    if (need + 1 > out_size) return -1;
    size_t o = 0;
    for (size_t i = 0; i < len; i += 3) {
        uint32_t v = in[i] << 16 | (i + 1 < len ? in[i + 1] << 8 : 0) | (i + 2 < len ? in[i + 2] : 0);
        out[o++] = A[v >> 18 & 63];
        out[o++] = A[v >> 12 & 63];
        out[o++] = i + 1 < len ? A[v >> 6 & 63] : '=';
        out[o++] = i + 2 < len ? A[v & 63] : '=';
    }
    out[o] = 0;
    return (int)o;
}

static int val(char c) {
    if (c >= 'A' && c <= 'Z') return c - 'A';
    if (c >= 'a' && c <= 'z') return c - 'a' + 26;
    if (c >= '0' && c <= '9') return c - '0' + 52;
    if (c == '+') return 62;
    if (c == '/') return 63;
    return -1;
}

int b64_decode(const char *in, size_t len, uint8_t *out, size_t out_size) {
    if (len % 4) return -1;
    size_t o = 0;
    for (size_t i = 0; i < len; i += 4) {
        int a = val(in[i]), b = val(in[i + 1]);
        int pad = (in[i + 2] == '=') + (in[i + 3] == '=');
        if (pad && i + 4 != len) return -1;
        int c = pad >= 2 ? 0 : val(in[i + 2]), d = pad ? 0 : val(in[i + 3]);
        if (a < 0 || b < 0 || c < 0 || d < 0) return -1;
        uint32_t v = a << 18 | b << 12 | c << 6 | d;
        int n = 3 - pad;
        if (o + n > out_size) return -1;
        out[o++] = v >> 16;
        if (n > 1) out[o++] = v >> 8 & 0xFF;
        if (n > 2) out[o++] = v & 0xFF;
    }
    return (int)o;
}
