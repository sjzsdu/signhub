import importlib.util
import json
import os


def load_module(path):
    spec = importlib.util.spec_from_file_location("autosign_minimax", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def main():
    default = os.path.join(os.path.expanduser("~"), "Codes", "autosign")
    autosign = os.environ.get("SIGNHUB_AUTOSIGN_DIR") or default
    path = os.path.join(autosign, "scripts", "minimax_signin.py")
    try:
        m = load_module(path)
        auth, code, msg = m.load_auth()
        if not auth:
            print(json.dumps({"error": msg or code or "NO_AUTH"}))
            return
        http, body = m.call(auth, m.USER_INFO_PATH, user_id="0", platform_name="mcode")
        if http != 200:
            print(json.dumps({"error": "HTTP %s" % http}))
            return
        info = ((body or {}).get("data") or {}).get("userInfo") or {}
        print(json.dumps({
            "name": info.get("name") or "",
            "phone": info.get("phone") or "",
            "email": info.get("email") or "",
            "userId": info.get("userID") or "",
        }))
    except Exception as e:  # keep the contract: always one JSON line
        print(json.dumps({"error": type(e).__name__}))


if __name__ == "__main__":
    main()
