#!/usr/bin/env python3
"""Read-only profile probe for 千问办公.

Reads the account's Playwright storage_state (QWENWORK_STATE_FILE), calls
/biz/user/v1/auth/me and prints one JSON line with presentation data only.
Cookies and tokens are never printed.
"""

import json
import os
import sys
import urllib.request

STATE_FILE = os.environ.get("QWENWORK_STATE_FILE", "")
API_BASE = os.environ.get("QWENWORK_API_BASE", "https://qwenwork.cn").rstrip("/")
TIMEOUT = float(os.environ.get("QWENWORK_TIMEOUT", "15"))


def emit(obj):
    print(json.dumps(obj, ensure_ascii=False))


def cookie_header():
    with open(STATE_FILE, encoding="utf-8") as f:
        state = json.load(f)
    pairs = []
    for c in state.get("cookies") or []:
        name, value = c.get("name"), c.get("value")
        if name and value is not None:
            pairs.append("%s=%s" % (name, value))
    if not pairs:
        raise RuntimeError("登录态里没有 Cookie，请重新登录千问办公")
    return "; ".join(pairs)


def main():
    try:
        req = urllib.request.Request(
            API_BASE + "/biz/user/v1/auth/me",
            headers={
                "Cookie": cookie_header(),
                "Accept": "application/json, text/plain, */*",
                "X-Client-Source": "web",
                "Origin": API_BASE,
                "User-Agent": "Mozilla/5.0 (X11; Linux x86_64) SignHub",
            },
            method="GET",
        )
        with urllib.request.urlopen(req, timeout=TIMEOUT) as resp:
            body = json.loads(resp.read().decode("utf-8", "replace"))
        if not isinstance(body, dict) or body.get("code") not in ("ok", "SUCCESS"):
            raise RuntimeError("用户信息接口返回异常")
        data = body.get("data") or {}
        for key in ("user", "userInfo"):
            nested = data.get(key)
            if isinstance(nested, dict):
                data = {**data, **nested}
        name = data.get("name") or data.get("nickname") or data.get("nickName") \
            or data.get("displayName") or data.get("username") or ""
        phone = data.get("phone") or data.get("mobile") or data.get("phoneNumber") or ""
        email = data.get("email") or ""
        uid = data.get("id") or data.get("userId") or data.get("uid") or ""
        emit({"name": str(name), "phone": str(phone), "email": str(email),
              "userId": str(uid)})
    except Exception as exc:  # noqa: BLE001 - helper reports failures as JSON
        emit({"error": str(exc)[:160]})
        sys.exit(1)


if __name__ == "__main__":
    main()
