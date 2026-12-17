#include "campfire.h"

static char *append(char *out, const char *text) {
  while (*text) *out++ = *text++;
  return out;
}

// JSON strings need at most six output bytes per input byte (\u00xx).
static char *escape(char *out, const char *text, size_t len) {
  const char *hex = "0123456789abcdef";
  for (size_t i = 0; i < len; ++i) {
    unsigned char c = text[i];
    if (c < 0x20) {
      out = append(out, "\\u00");
      *out++ = hex[c >> 4];
      *out++ = hex[c & 15];
    } else {
      if (c == '"' || c == '\\') *out++ = '\\';
      *out++ = c;
    }
  }
  return out;
}

static size_t endpoint(char *url) {
  char *token = append(url, "https://api.telegram.org/bot");
  size_t n = cf_required(CF_LITERAL("setting.bot_token"), token, 256);
  if (!n) return 0;
  // Keep the credential in a single path segment.
  for (size_t i = 0; i < n; ++i) {
    char c = token[i];
    if (!(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'z') &&
        !(c >= 'A' && c <= 'Z') && c != ':' && c != '-' && c != '_')
      return 0;
  }
  return append(token + n, "/sendMessage") - url;
}

int handle(void) {
  char url[320], chat[256];
  size_t url_len = endpoint(url);
  size_t chat_len = cf_required(CF_LITERAL("setting.chat_id"), chat, sizeof(chat));
  if (!url_len || !chat_len) return CF_FAILED;

  enum { max_text = 4096, max_server = 256, max_title = 1024, max_body = 8192 };
  char text[max_server + max_title + max_body + 4];
  text[0] = '[';
  size_t server = cf_required(CF_LITERAL("event.server_id"), text + 1, max_server);
  if (!server) return CF_FAILED;
  char *title = append(text + 1 + server, "] ");
  size_t title_len = cf_required(CF_LITERAL("event.title"), title, max_title);
  if (!title_len) return CF_FAILED;
  size_t len = title + title_len - text;
  int body = cf_read(CF_LITERAL("event.body"), text + len + 1, max_body);
  if (body < CF_MISSING || body > max_body) return CF_FAILED;
  if (body > 0) {
    text[len] = '\n';
    len += 1 + body;
    // Bound by bytes rather than characters and never split a UTF-8 sequence.
    if (len > max_text) {
      len = max_text;
      while ((text[len] & 0xc0) == 0x80) --len;
    }
  }

  char json[6 * (max_text + sizeof(chat)) + 128];
  char *p = append(json, "{\"chat_id\":\"");
  p = escape(p, chat, chat_len);
  p = append(p, "\",\"text\":\"");
  p = escape(p, text, len);
  p = append(p, "\",\"link_preview_options\":{\"is_disabled\":true}}");
  if (cf_header(CF_LITERAL("Content-Type"), CF_LITERAL("application/json")) != 0)
    return CF_FAILED;
  int status = cf_http(CF_POST, url, url_len, json, p - json, NULL, 0, NULL);
  if (status == 429) return CF_RETRY;
  return status >= 200 && status < 300 ? CF_OK : CF_FAILED;
}
