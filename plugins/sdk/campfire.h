#ifndef CAMPFIRE_H
#define CAMPFIRE_H

#include <stddef.h>

// Campfire plugin API v1. All strings are UTF-8 byte spans, without a NUL.
#define CF_LITERAL(s) (s), (sizeof(s) - 1)

enum { CF_OK = 0, CF_FAILED = 1, CF_RETRY = 2 };
enum { CF_MISSING = -1, CF_INVALID = -2 };

// Implement this entry point. Each invocation gets fresh linear memory.
__attribute__((export_name("handle"))) int handle(void);

// Returns the full byte count, CF_MISSING or CF_INVALID. If the value is
// larger than capacity, no bytes are written.
__attribute__((import_module("campfire"), import_name("read")))
int cf_read(const char *key, size_t key_len, void *out, size_t capacity);

// For a required, nonempty value, collapse missing, invalid and oversize to 0.
static inline size_t cf_required(const char *key, size_t key_len, void *out,
                                 size_t capacity) {
  int n = cf_read(key, key_len, out, capacity);
  return n > 0 && (size_t)n <= capacity ? (size_t)n : 0;
}

// Pass the bare storage key. A zero-length value deletes it. Returns 0 or -1.
__attribute__((import_module("campfire"), import_name("put")))
int cf_put(const char *key, size_t key_len, const void *value, size_t value_len);

enum cf_http_method { CF_GET = 1, CF_POST = 2, CF_PUT = 3 };

// Set a unique application header before cf_http. Returns 0 on success.
// Invalid or reserved headers return -1 and prevent the request.
__attribute__((import_module("campfire"), import_name("header")))
int cf_header(const char *name, size_t name_len, const char *value,
              size_t value_len);

// One HTTPS request per invocation. GET takes NULL, 0; POST and PUT take
// arbitrary bytes. Set Content-Type with cf_header when needed.
// Returns the HTTP status or -1. On a status, out_len (if non-NULL) receives
// the full byte count. Only a fitting response is copied, without a terminator.
__attribute__((import_module("campfire"), import_name("http")))
int cf_http(enum cf_http_method method, const char *url, size_t url_len,
            const void *body, size_t body_len, void *out, size_t capacity,
            size_t *out_len);

#endif
