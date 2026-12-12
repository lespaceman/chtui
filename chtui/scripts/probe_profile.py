import json, sys, os, urllib.request
sess = json.load(open(os.path.expanduser("~/Library/Application Support/chtui/session.json")))
uid = int(sys.argv[1])
req = urllib.request.Request("https://www.clubhouseapi.com/api/get_profile",
    data=json.dumps({"user_id": uid}).encode(), method="POST", headers={
    "CH-Languages": "en-US", "CH-Locale": "en_US", "CH-AppVersion": "24.01.02", "CH-AppBuild": "3375",
    "Accept": "application/json", "Content-Type": "application/json; charset=utf-8",
    "User-Agent": "clubhouse/3375 (iPhone; iOS 17.1.2; Scale/3.00)",
    "CH-DeviceId": sess["device_id"], "CH-UserID": str(sess["user_id"]),
    "Authorization": "Token " + sess["token"]})
try:
    print(json.dumps(json.load(urllib.request.urlopen(req, timeout=20)), indent=2))
except urllib.error.HTTPError as e:
    print(e.code, e.read()[:500])
