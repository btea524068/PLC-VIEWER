"""End-to-end test: drives the real program in a browser against simulated PLCs.
usage: python tests/e2e.py <program> <simplc> <evidence-dir>"""
import json, os, re, shutil, subprocess, sys, tempfile, time, traceback, urllib.request, zipfile
from playwright.sync_api import sync_playwright, expect

APP, SIM, OUT = (os.path.abspath(a) for a in sys.argv[1:4])
shutil.rmtree(OUT, ignore_errors=True); os.makedirs(OUT + "/screenshots")
WORK = tempfile.mkdtemp(); DATA = WORK + "/data"
PORT = 8765; BASE = f"http://127.0.0.1:{PORT}"
X, Y, M, D, B, W = 156, 157, 144, 168, 160, 180
expect.set_options(timeout=8000)
procs, results, errors = [], [], []

def get(url): return json.load(urllib.request.urlopen(url, timeout=5))
def sim(i, path): return get(f"http://127.0.0.1:{6010+i}/{path}")
def bit(i, code, num, v=None): return sim(i, f"bit?code={code}&num={num}" + ("" if v is None else f"&v={int(v)}"))
def word(i, code, num, v=None): return sim(i, f"word?code={code}&num={num}" + ("" if v is None else f"&v={v}"))
def wait(fn, what, sec=8):
    end = time.time() + sec
    while time.time() < end:
        try:
            if fn(): return
        except Exception: pass
        time.sleep(0.05)
    raise AssertionError("timeout: " + what)
def start_app():
    p = subprocess.Popen([APP, "-port", str(PORT), "-data", DATA, "-nobrowser"], stdout=open(OUT + "/program.log", "a"), stderr=subprocess.STDOUT)
    procs.append(p); wait(lambda: get(BASE + "/api/ping")["app"] == "plcmonitor", "program start", 15); return p
def project(): return get(BASE + "/api/state")["project"]
def hist(): return get(BASE + "/api/history")

for i in range(3):
    procs.append(subprocess.Popen([SIM, "-port", str(5010+i), "-ctl", str(6010+i)]))
    wait(lambda: sim(i, "frames") is not False or True, "sim")
    wait(lambda: bit(i, M, 0) is False, "sim ready")

pw = sync_playwright().start()
browser = pw.chromium.launch()

def newpage(**kw):
    ctx = browser.new_context(accept_downloads=True, locale="zh-TW", **kw)
    pg = ctx.new_page()
    pg.on("pageerror", lambda e: errors.append(str(e)))
    pg.goto(BASE); expect(pg.locator("#time")).not_to_be_empty()
    return pg

def dlg(pg): return pg.locator("dialog").last
def fld(pg, label):
    return dlg(pg).locator(f"xpath=.//label[starts-with(normalize-space(text()),'{label}')]/*[self::input or self::select or self::textarea]").first
def btn(scope, name): return scope.get_by_role("button", name=name, exact=True).first
def tab(pg, key): pg.locator(f"#tabs [data-tab={key}]").click()
def ok(pg, name="儲存"):
    btn(dlg(pg), name).click(); expect(pg.locator("dialog")).to_have_count(0)
def row(pg, text): return pg.locator(".pt", has=pg.locator(".addr", has_text=re.compile("^" + re.escape(text) + "(?![0-9A-F.])"))).first
def lamp(pg, addr, v): expect(row(pg, addr).locator(".lamp")).to_have_text(v)
def shot(pg, name, full=True):
    if "FAIL" not in name and "down" not in name and "offline" not in name and "stopped" not in name: time.sleep(.6)
    pg.screenshot(path=f"{OUT}/screenshots/{name}.png", full_page=full)

def test(ids, title):
    def deco(fn):
        t = time.time(); key = ids.split()[0]
        try:
            ev = fn() or ""; res = "通過"
            shot(P, key)
        except Exception as e:
            res = "失敗"; ev = f"{type(e).__name__}: {e}"[:900]; traceback.print_exc()
            try: shot(P, key + "_FAIL")
            except Exception: pass
            try:
                while P.locator("dialog").count(): P.keyboard.press("Escape"); time.sleep(.2)
            except Exception: pass
        results.append(dict(ids=ids, title=title, result=res, evidence=ev, sec=round(time.time()-t, 1)))
        print(res, ids, title, ev[:300], flush=True)
    return deco

app = start_app()
P = newpage(viewport={"width": 1366, "height": 860})

@test("A01", "單一執行檔啟動、內含網頁")
def _():
    alone = WORK + "/alone"; os.makedirs(alone)
    exe = alone + "/" + os.path.basename(APP); shutil.copy(APP, exe)
    p = subprocess.Popen([exe, "-port", "8799", "-nobrowser"], cwd=alone, stdout=subprocess.DEVNULL); procs.append(p)
    wait(lambda: get("http://127.0.0.1:8799/api/ping"), "standalone start", 15)
    html = urllib.request.urlopen("http://127.0.0.1:8799/").read().decode()
    assert "三菱PLC監控系統" in html and os.path.isdir(alone + "/資料"); p.kill()
    return "資料夾裡只放執行檔即可啟動並提供網頁，自動建立「資料」資料夾"

@test("A03 A06 A07", "新增 3 台 PLC、同時連線、狀態顯示")
def _():
    tab(P, "set")
    for name, model, port, proto in [("印刷機", "FX5", 5010, "tcp"), ("堆疊機", "iQ-R", 5011, "tcp"), ("糊盒機", "FX5", 5012, "udp")]:
        btn(P.locator("#page"), "＋ 新增 PLC").click()
        fld(P, "名稱").fill(name); fld(P, "機型").select_option(model); fld(P, "IP").fill("127.0.0.1")
        fld(P, "埠號").fill(str(port)); fld(P, "協定").select_option(proto); ok(P)
    for name in ["印刷機", "堆疊機", "糊盒機"]:
        expect(P.locator("#chips .chip", has_text=name)).to_contain_text("已連線")
    assert all(sim(i, "frames") for i in range(3))
    return "畫面三台皆「已連線」；三台模擬 PLC 都收到 SLMP 封包（糊盒機走 UDP）"

@test("A04 A05", "編輯與刪除 PLC")
def _():
    tab(P, "set"); btn(P.locator("#page"), "＋ 新增 PLC").click()
    fld(P, "名稱").fill("暫時"); fld(P, "IP").fill("127.0.0.1"); fld(P, "埠號").fill("5010"); ok(P)
    P.locator("tr", has_text="暫時").get_by_role("button", name="編輯").click(); fld(P, "名稱").fill("暫時改名"); ok(P)
    assert [p["name"] for p in project()["plcs"]][-1] == "暫時改名"; shot(P, "A04_edited")
    P.locator("tr", has_text="暫時改名").get_by_role("button", name="刪除").click(); ok(P, "確定")
    assert len(project()["plcs"]) == 3
    return "改名後清單更新；刪除後剩 3 台"

@test("A12", "不可用的埠號被擋下")
def _():
    tab(P, "set"); btn(P.locator("#page"), "＋ 新增 PLC").click()
    msgs = []
    for port in ["5555", "70000"]:
        fld(P, "名稱").fill("X"); fld(P, "埠號").fill(port); btn(dlg(P), "儲存").click()
        expect(dlg(P).locator(".err")).to_contain_text("埠號不可用"); msgs.append(port)
    shot(P, "A12_message", False); btn(dlg(P), "取消").click()
    assert len(project()["plcs"]) == 3
    return "5555、70000 皆顯示「埠號不可用」且未存入"

@test("C04 C02 B01", "批量連續新增；一頁兩組 16 點；FX5 八進位、iQ-R 十六進位")
def _():
    tab(P, "io"); ev = []
    for plc, start, n in [("印刷機", "X0", 96), ("堆疊機", "X0", 32), ("印刷機", "Y0", 32), ("印刷機", "M100", 40), ("印刷機", "D0.0", 32)]:
        btn(P.locator("#page"), "＋ 批量新增").click(); fld(P, "PLC").select_option(label=plc)
        fld(P, "起始軟元件").fill(start); fld(P, "點數").fill(str(n)); ok(P, "新增")
    names = [g["name"] for g in project()["ioPages"]]
    assert names == ["X0～X37", "X40～X77", "X100～X137", "X0～X1F", "Y0～Y37", "M100～M131", "M132～M139", "D0.0～D1.F"], names
    btn(P.locator(".quick"), "X0～X37").click()
    g = P.locator(".group"); expect(g).to_have_count(2)
    for k in range(2): expect(g.nth(k).locator(".pt")).to_have_count(16)
    expect(g.nth(0).locator("h2")).to_contain_text("X0 ～ X17"); expect(g.nth(1).locator("h2")).to_contain_text("X20 ～ X37")
    shot(P, "B01_FX5_octal")
    btn(P.locator(".quick"), "X0～X1F").click(); expect(P.locator(".group").nth(1).locator("h2")).to_contain_text("X10 ～ X1F")
    shot(P, "B01_iQR_hex")
    return "產生頁面：" + "、".join(names)

@test("C01 B02 B03", "指示燈即時顯示（X、Y、M、D.b），換算位址正確")
def _():
    tab(P, "io"); out = []
    for page, addr, i, code, num in [("X0～X37", "X20", 0, X, 16), ("X100～X137", "X100", 0, X, 64), ("X0～X1F", "X1F", 1, X, 31), ("Y0～Y37", "Y17", 0, Y, 15), ("M100～M131", "M101", 0, M, 101)]:
        btn(P.locator(".quick"), page).click(); lamp(P, addr, "OFF"); bit(i, code, num, 1); lamp(P, addr, "ON")
        out.append(f"{addr}→點序號{num}")
        shot(P, "C01_" + addr)
        bit(i, code, num, 0); lamp(P, addr, "OFF")
    btn(P.locator(".quick"), "D0.0～D1.F").click(); word(0, D, 0, 0x8001); word(0, D, 1, 2)
    for a, v in [("D0.0", "ON"), ("D0.1", "OFF"), ("D0.F", "ON"), ("D1.1", "ON")]: lamp(P, a, v)
    shot(P, "B03_wordbits"); word(0, D, 0, 0); word(0, D, 1, 0)
    return "改模擬 PLC 值，燈跟著亮滅：" + "、".join(out) + "；D0=8001H 時 D0.0、D0.F 亮"

@test("B02", "其他軟元件 L、B、SB、SM、F、W 位元")
def _():
    btn(P.locator("#page"), "＋ 空白頁").click(); fld(P, "頁面名稱").fill("其他軟元件")
    cases = [("L5", 146, 5), ("B1A", B, 26), ("SB1F", 161, 31), ("SM400", 145, 400), ("F7", 147, 7), ("W1F.3", W, 31)]
    for k, (dev, *_x) in enumerate(cases):
        btn(dlg(P), "＋ 新增一點").click()
        tr = dlg(P).locator("tbody tr").nth(k); tr.get_by_label("軟元件").fill(dev); tr.get_by_label("名稱").fill("測試" + dev)
    ok(P)
    for dev, code, num in cases:
        if dev.startswith("W"): word(0, W, num, 8)
        else: bit(0, code, num, 1)
        lamp(P, dev, "ON")
    for code in (SD, ) if False else (): pass
    return "L5、B1A、SB1F、SM400、F7、W1F.3 皆讀到 ON"

@test("B07", "打錯位址被擋；超出 PLC 範圍只影響該點")
def _():
    msgs = []
    for bad in ["X8", "D100", "Q1"]:
        P.get_by_role("button", name="✎ 編輯本頁").click(); btn(dlg(P), "＋ 新增一點").click()
        dlg(P).locator("tbody tr").last.get_by_label("軟元件").fill(bad); btn(dlg(P), "儲存").click()
        expect(dlg(P).locator(".err")).not_to_be_empty(); msgs.append(dlg(P).locator(".err").inner_text())
        shot(P, "B07_" + bad, False); btn(dlg(P), "取消").click()
    P.get_by_role("button", name="✎ 編輯本頁").click(); btn(dlg(P), "＋ 新增一點").click()
    dlg(P).locator("tbody tr").last.get_by_label("軟元件").fill("D9000.0"); ok(P)
    lamp(P, "D9000.0", "錯誤"); lamp(P, "L5", "ON")
    expect(P.locator("#chips .chip", has_text="印刷機")).to_contain_text("已連線")
    return "；".join(msgs) + "；D9000.0 顯示「錯誤」，同頁其他點與連線正常"

@test("B04", "RX/RY 指定網路種類與對應軟元件")
def _():
    tab(P, "set"); P.locator("tr", has_text="堆疊機").get_by_role("button", name="編輯").click()
    fld(P, "遠端 IO").select_option("CC-Link IE TSN"); fld(P, "RX0").fill("X1000"); fld(P, "RY0").fill("M2000"); ok(P)
    tab(P, "io"); btn(P.locator("#page"), "＋ 批量新增").click(); fld(P, "PLC").select_option(label="堆疊機")
    fld(P, "起始軟元件").fill("RX0"); fld(P, "點數").fill("16"); ok(P, "新增")
    bit(1, X, 0x1003, 1); lamp(P, "RX3", "ON"); lamp(P, "RX2", "OFF"); shot(P, "B04_RX")
    btn(P.locator("#page"), "＋ 批量新增").click(); fld(P, "PLC").select_option(label="堆疊機")
    fld(P, "起始軟元件").fill("RY0"); fld(P, "點數").fill("16"); ok(P, "新增")
    bit(1, M, 2005, 1); lamp(P, "RY5", "ON")
    return "RX0→X1000：X1003 ON 時 RX3 亮；RY0→M2000：M2005 ON 時 RY5 亮"

@test("C07 C08", "強制按鈕顯示/隱藏、強制切換、被 PLC 覆蓋時顯示實際狀態")
def _():
    tab(P, "io"); btn(P.locator(".quick"), "Y0～Y37").click()
    expect(P.get_by_role("button", name="強制切換")).to_have_count(0); shot(P, "C07_hidden")
    btn(P.locator("#page"), "顯示強制按鈕").click(); expect(P.get_by_role("button", name="強制切換")).to_have_count(32); shot(P, "C07_shown")
    row(P, "Y0").get_by_role("button").click(); wait(lambda: bit(0, Y, 0), "Y0 on"); lamp(P, "Y0", "ON")
    row(P, "Y0").get_by_role("button").click(); wait(lambda: not bit(0, Y, 0), "Y0 off"); lamp(P, "Y0", "OFF")
    sim(0, f"force?code={Y}&num=1&v=0"); sim(0, "writes?clear=1")
    row(P, "Y1").get_by_role("button").click(); wait(lambda: any("true" in w for w in sim(0, "writes")), "write sent")
    time.sleep(.8); lamp(P, "Y1", "OFF"); sim(0, f"force?code={Y}&num=1")
    btn(P.locator("#page"), "隱藏強制按鈕").click(); expect(P.get_by_role("button", name="強制切換")).to_have_count(0)
    return "Y0 實際 ON/OFF 切換成功；模擬程式鎖住 Y1=OFF 時有送出寫入，燈仍顯示 OFF"

@test("C09", "D.b 強制只改該位元")
def _():
    btn(P.locator(".quick"), "D0.0～D1.F").click(); word(0, D, 0, 0x00F0)
    btn(P.locator("#page"), "顯示強制按鈕").click(); lamp(P, "D0.4", "ON")
    row(P, "D0.0").get_by_role("button").click(); wait(lambda: word(0, D, 0) == 0x00F1, "bit set")
    row(P, "D0.4").get_by_role("button").click(); wait(lambda: word(0, D, 0) == 0x00E1, "bit clear")
    btn(P.locator("#page"), "隱藏強制按鈕").click(); word(0, D, 0, 0)
    return "D0：00F0H → 按 D0.0 得 00F1H → 按 D0.4 得 00E1H，其他位元不變"

@test("C03", "快速切換按鈕與上一頁/下一頁")
def _():
    btn(P.locator(".quick"), "X0～X37").click(); expect(P.locator(".group h2").first).to_contain_text("X0 ～ X17")
    btn(P.locator(".quick"), "X100～X137").click(); expect(P.locator(".group h2").first).to_contain_text("X100 ～ X117")
    P.get_by_role("button", name="上一頁").click(); expect(P.locator(".group h2").first).to_contain_text("X40 ～ X57")
    P.get_by_role("button", name="下一頁").click(); expect(P.locator(".group h2").first).to_contain_text("X100 ～ X117")
    P.locator("#plcFilter").select_option(label="堆疊機"); expect(P.locator(".quick").get_by_role("button", name="Y0～Y37")).to_have_count(0); shot(P, "C03_filter")
    P.locator("#plcFilter").select_option("")
    return "X0～X37 ↔ X100～X137 切換、‹ › 換頁、依 PLC 篩選"

@test("C05 C06", "單點新增/改名/改軟元件/換 PLC、刪點、頁改名、排序、刪頁")
def _():
    btn(P.locator("#page"), "＋ 空白頁").click(); fld(P, "頁面名稱").fill("臨時頁")
    for k, dev in enumerate(["M10", "M11"]):
        btn(dlg(P), "＋ 新增一點").click(); tr = dlg(P).locator("tbody tr").nth(k)
        tr.get_by_label("軟元件").fill(dev); tr.get_by_label("名稱").fill(f"點{k}")
    ok(P)
    P.get_by_role("button", name="✎ 編輯本頁").click(); tr = dlg(P).locator("tbody tr").first
    tr.get_by_label("PLC").select_option(label="堆疊機"); tr.get_by_label("軟元件").fill("M55"); tr.get_by_label("名稱").fill("改過的名稱")
    fld(P, "頁面名稱").fill("臨時頁改名"); ok(P)
    bit(1, M, 55, 1); lamp(P, "M55", "ON"); expect(row(P, "M55")).to_contain_text("改過的名稱"); shot(P, "C05_edited")
    P.get_by_role("button", name="✎ 編輯本頁").click(); dlg(P).get_by_role("button", name="刪除這點").nth(1).click(); ok(P)
    expect(P.locator(".pt")).to_have_count(1)
    before = [g["name"] for g in project()["ioPages"]].index("臨時頁改名")
    P.get_by_role("button", name="✎ 編輯本頁").click(); btn(dlg(P), "頁面往前移").click()
    wait(lambda: [g["name"] for g in project()["ioPages"]].index("臨時頁改名") == before-1, "moved"); btn(dlg(P), "取消").click()
    P.reload(); tab(P, "io"); btn(P.locator(".quick"), "臨時頁改名").click()
    P.get_by_role("button", name="✎ 編輯本頁").click(); btn(dlg(P), "刪除本頁").click(); ok(P, "確定")
    wait(lambda: "臨時頁改名" not in [g["name"] for g in project()["ioPages"]], "deleted")
    while P.locator("dialog").count(): P.keyboard.press("Escape")
    bit(1, M, 55, 0)
    return "新增→改名/換PLC/改位址→刪點→前移→刪頁 全部生效"

@test("D01 D02", "多個手動頁面自訂名稱；新增、批量新增、刪除、排序")
def _():
    tab(P, "man")
    for n in ["送紙部", "開槽部", "要刪的頁"]:
        btn(P.locator("#page"), "＋ 新增頁面").click(); fld(P, "頁面名稱").fill(n); ok(P)
    P.get_by_role("button", name="✎ 頁面改名／排序／刪除").click(); btn(dlg(P), "刪除頁面").click(); ok(P, "確定")
    while P.locator("dialog").count(): P.keyboard.press("Escape")
    btn(P.locator(".quick"), "開槽部").click(); P.get_by_role("button", name="✎ 頁面改名／排序／刪除").click(); fld(P, "頁面名稱").fill("開槽模切"); ok(P)
    assert [g["name"] for g in project()["manual"]] == ["送紙部", "開槽模切"]
    btn(P.locator(".quick"), "送紙部").click()
    btn(P.locator("#page"), "＋ 新增一列").click(); fld(P, "名稱").fill("送紙後擋板"); fld(P, "＋ 按鈕").fill("M200"); fld(P, "－ 按鈕").fill("M201")
    fld(P, "數值軟元件").fill("D300"); fld(P, "數值類型").select_option("i16"); fld(P, "數值樣式").fill("4.1"); ok(P)
    btn(P.locator("#page"), "＋ 批量新增").click(); fld(P, "幾列").fill("3"); fld(P, "名稱開頭").fill("輔助軸"); fld(P, "＋ 起始").fill("M210"); fld(P, "－ 起始").fill("M220"); fld(P, "數值起始").fill("D310"); fld(P, "數值類型").select_option("f32"); ok(P, "新增")
    rows = project()["manual"][0]["rows"]
    assert [(r["plus"], r["dev"]) for r in rows] == [("M200", "D300"), ("M210", "D310"), ("M211", "D312"), ("M212", "D314")], rows
    P.get_by_role("button", name="編輯 輔助軸 3").click(); btn(dlg(P), "上移").click()
    wait(lambda: project()["manual"][0]["rows"][2]["name"] == "輔助軸 3", "up"); btn(dlg(P), "取消").click()
    P.reload(); tab(P, "man")
    P.get_by_role("button", name="編輯 輔助軸 2").click(); btn(dlg(P), "刪除此列").click(); expect(P.locator("dialog")).to_have_count(0)
    expect(P.locator(".mrow")).to_have_count(3)
    return "頁面：送紙部、開槽模切；批量產生 M210~、D310/312/314（實數占 2 字元）；上移、刪除生效"

def center(pg, name):
    b = pg.get_by_role("button", name=name, exact=True); b.scroll_into_view_if_needed(); bb = b.bounding_box()
    return bb["x"] + bb["width"]/2, bb["y"] + bb["height"]/2

@test("D04", "＋／－ 按住 ON、放開 OFF")
def _():
    btn(P.locator(".quick"), "送紙部").click(); out = []
    for name, num in [("送紙後擋板 ＋", 200), ("送紙後擋板 －", 201)]:
        x, y = center(P, name); P.mouse.move(x, y); P.mouse.down(); wait(lambda: bit(0, M, num), "on")
        time.sleep(3); assert bit(0, M, num), "dropped while held"; shot(P, f"D04_M{num}_held", False)
        t = time.time(); P.mouse.up(); wait(lambda: not bit(0, M, num), "off"); out.append(f"M{num} 放開後 {int((time.time()-t)*1000)}ms OFF")
    return "按住 3 秒期間保持 ON；" + "、".join(out)

@test("D05", "網頁關閉/切背景/手機斷網時自動 OFF")
def _():
    out = []
    for how in ["關閉分頁", "切到背景", "斷網"]:
        q = newpage(viewport={"width": 390, "height": 844}, has_touch=True, is_mobile=True)
        tab(q, "man"); x, y = center(q, "送紙後擋板 ＋"); q.mouse.move(x, y); q.mouse.down(); wait(lambda: bit(0, M, 200), how + " on")
        t = time.time()
        if how == "關閉分頁": q.context.close()
        elif how == "切到背景": q.evaluate("Object.defineProperty(document,'hidden',{get:()=>true});document.dispatchEvent(new Event('visibilitychange'))")
        else: q.context.set_offline(True)
        wait(lambda: not bit(0, M, 200), how + " off", 5); out.append(f"{how} {int((time.time()-t)*1000)}ms")
        if how == "斷網":
            expect(q.locator(".banner")).to_contain_text("連線途中斷線"); shot(q, "A09_offline", False)
            q.context.set_offline(False); expect(q.locator(".banner")).to_have_count(0)
        if how != "關閉分頁": q.context.close()
    return "M200 自動 OFF：" + "、".join(out)

@test("A08 A07", "PLC 途中斷線明顯警示、自動重連")
def _():
    tab(P, "io"); sim(1, "down")
    expect(P.locator(".banner")).to_contain_text("堆疊機 連線途中斷線"); expect(P.locator("#chips .chip", has_text="堆疊機")).to_contain_text("斷線")
    expect(P.locator("#chips .chip", has_text="印刷機")).to_contain_text("已連線"); shot(P, "A08_down", False)
    sim(1, "up"); expect(P.locator(".banner")).to_have_count(0); expect(P.locator("#chips .chip", has_text="堆疊機")).to_contain_text("已連線")
    return "停掉堆疊機模擬器 → 紅色警示條、其他台不受影響；恢復後自動重連、警示消失"

@test("D06", "按住時 PLC 斷線，重連後補寫 OFF")
def _():
    tab(P, "man"); btn(P.locator(".quick"), "送紙部").click()
    x, y = center(P, "送紙後擋板 ＋"); P.mouse.move(x, y); P.mouse.down(); wait(lambda: bit(0, M, 200), "on")
    sim(0, "down"); expect(P.locator(".banner")).to_contain_text("印刷機"); P.mouse.up(); time.sleep(1.5)
    assert bit(0, M, 200), "sim keeps value"; sim(0, "writes?clear=1"); sim(0, "up")
    wait(lambda: not bit(0, M, 200), "off after reconnect"); expect(P.locator(".banner")).to_have_count(0)
    return "斷線期間 PLC 內 M200 仍為 1，重連後程式補寫 OFF：" + str(sim(0, "writes"))

@test("A09", "瀏覽器與電腦程式斷線警示")
def _():
    global app
    app.kill(); expect(P.locator(".banner")).to_contain_text("連線途中斷線"); shot(P, "A09_program_stopped", False)
    app = start_app(); expect(P.locator(".banner")).to_have_count(0, timeout=10000)
    return "關掉程式 → 網頁紅色警示「連線途中斷線」；程式重開後自動恢復"

@test("D07 B05 B06", "數值顯示與寫入：各型態與樣式")
def _():
    tab(P, "man"); btn(P.locator("#page"), "＋ 新增頁面").click(); fld(P, "頁面名稱").fill("型態"); ok(P)
    cases = [("u16", "", "65535", 400), ("i16", "4.1", "-12.5", 402), ("u32", "", "4000000000", 404), ("i32", "4.2", "-1234.56", 406), ("f32", "4.2", "1234.56", 408), ("f64", "", "3.14159265", 410)]
    for typ, fmt, val, d in cases:
        btn(P.locator("#page"), "＋ 新增一列").click(); fld(P, "名稱").fill(typ); fld(P, "數值軟元件").fill(f"D{d}"); fld(P, "數值類型").select_option(typ); fld(P, "數值樣式").fill(fmt); ok(P)
    for typ, fmt, val, d in cases:
        r = P.locator(".mrow", has=P.get_by_role("button", name=f"編輯 {typ}", exact=True))
        expect(r.locator(".val span")).not_to_have_text("--"); r.locator(".val").click(); fld(P, "新數值").fill(val); btn(dlg(P), "寫入").click(); expect(P.locator("dialog")).to_have_count(0)
        expect(r.locator(".val span")).to_have_text(val)
    import struct
    reg = lambda d, n: b"".join(struct.pack("<H", word(0, D, d+k)) for k in range(n))
    got = [struct.unpack("<H", reg(400, 1))[0], struct.unpack("<h", reg(402, 1))[0], struct.unpack("<I", reg(404, 2))[0], struct.unpack("<i", reg(406, 2))[0], round(struct.unpack("<f", reg(408, 2))[0], 2), struct.unpack("<d", reg(410, 4))[0]]
    assert got == [65535, -125, 4000000000, -123456, 1234.56, 3.14159265], got
    shot(P, "B05_values")
    r = P.locator(".mrow", has=P.get_by_role("button", name="編輯 f32", exact=True)); msgs = []
    for bad in ["12345", "1.234"]:
        r.locator(".val").click(); fld(P, "新數值").fill(bad); btn(dlg(P), "寫入").click()
        expect(dlg(P).locator(".err")).to_contain_text("超出樣式"); msgs.append(dlg(P).locator(".err").inner_text()); shot(P, "B06_limit_" + bad, False); btn(dlg(P), "取消").click()
    return f"PLC 暫存器實際內容：{got}；超出樣式：{msgs}"

def make_xlsx(path, rows):
    def cell(c, r, v):
        ref = f"{chr(65+c)}{r}"
        if isinstance(v, (int, float)): return f'<c r="{ref}"><v>{v}</v></c>'
        return f'<c r="{ref}" t="inlineStr"><is><t>{v}</t></is></c>'
    data = "".join(f'<row r="{i+1}">' + "".join(cell(c, i+1, v) for c, v in enumerate(r)) + "</row>" for i, r in enumerate(rows))
    ns = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"; rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
    z = zipfile.ZipFile(path, "w")
    z.writestr("xl/workbook.xml", f'<workbook xmlns="{ns}" xmlns:r="{rel}"><sheets><sheet name="a" sheetId="1" r:id="rId1"/></sheets></workbook>')
    z.writestr("xl/_rels/workbook.xml.rels", f'<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="worksheets/sheet1.xml" Type="x"/></Relationships>')
    z.writestr("xl/worksheets/sheet1.xml", f'<worksheet xmlns="{ns}"><sheetData>{data}</sheetData></worksheet>'); z.close()

HEAD = ["序", "PLC", "軟元件位址", "名稱", "樣式", "類型", "＋軟元件", "－軟元件"]
def do_import(pg, target, path=None, text=None, mode="append", page=None, plc=None, preview_name=None):
    if path: fld(pg, "檔案").set_input_files(path)
    if text: dlg(pg).locator("textarea").fill(text)
    if plc: fld(pg, "預設 PLC").select_option(label=plc)
    fld(pg, "匯入到").select_option(target); fld(pg, "方式").select_option(mode)
    if page: fld(pg, "手動頁面").fill(page)
    btn(dlg(pg), "預覽").click(); expect(dlg(pg).locator("table")).to_be_visible()
    if preview_name: shot(pg, preview_name, False)
    ok(pg, "匯入")

@test("F01 F03 F04", "匯入 Excel 到 IO 頁，預覽標示錯誤列")
def _():
    f = WORK + "/io.xlsx"
    make_xlsx(f, [HEAD[:6], [1, "印刷機", "M500", "吸風馬達", "", "位"], [2, "堆疊機", "M501", "疊紙台上升", "", "位"], [3, "印刷機", "X8", "錯的位址", "", "位"], [4, "不存在", "M502", "錯的PLC", "", "位"]])
    tab(P, "io"); btn(P.locator("#page"), "匯入 Excel").click(); fld(P, "檔案").set_input_files(f); btn(dlg(P), "預覽").click()
    expect(dlg(P).locator("tr.bad")).to_have_count(2); expect(dlg(P)).to_contain_text("可匯入 2 列"); shot(P, "F04_preview", False); ok(P, "匯入")
    expect(row(P, "M500")).to_contain_text("吸風馬達"); expect(row(P, "M501")).to_contain_text("疊紙台上升")
    bit(1, M, 501, 1); lamp(P, "M501", "ON")
    return "4 列中 2 列匯入、2 列（X8、不存在的PLC）紅色略過；匯入的燈可動作"

@test("D03", "名稱可下拉選匯入過的名稱（自動帶軟元件）")
def _():
    f = WORK + "/man.xlsx"
    make_xlsx(f, [HEAD, [1, "印刷機", "D600", "刀座寬度", 4.1, "有符16位", "M600", "M601"], [2, "印刷機", "D602", "印刷相位", 4.2, "單經度實數", "M602", "M603"]])
    tab(P, "man"); btn(P.locator("#page"), "匯入 Excel").click(); do_import(P, "man", f, page="匯入測試")
    expect(P.locator(".mrow")).to_have_count(2)
    sel = P.locator(".mrow select").first; opt = [o for o in sel.locator("option").all_inner_texts() if o.startswith("印刷相位")][0]
    sel.select_option(label=opt)
    wait(lambda: [r for g in project()["manual"] if g["name"] == "匯入測試" for r in g["rows"]][0]["plus"] == "M602", "rebound")
    shot(P, "D03_dropdown")
    btn(P.locator("#page"), "＋ 新增一列").click(); fld(P, "匯入清單").select_option(index=[i for i, t in enumerate(fld(P, "匯入清單").locator("option").all_inner_texts()) if t.startswith("刀座寬度")][0])
    assert fld(P, "＋ 按鈕").input_value() == "M600" and fld(P, "數值軟元件").input_value() == "D600"
    fld(P, "名稱").fill("自己輸入的名稱"); ok(P); expect(P.get_by_role("button", name="編輯 自己輸入的名稱")).to_be_visible()
    return "列上下拉改選「印刷相位」後軟元件變 M602/M603/D602；新增列選清單自動帶入；名稱也可自行輸入"

@test("F02", "匯入 CSV(Big5)、TXT(UTF-8)、貼上文字、取代模式")
def _():
    head = "序,軟元件位址,名稱,樣式,類型\n"
    b5 = WORK + "/big5.csv"; open(b5, "wb").write((head + "1,M700,大五碼名稱,,位\n").encode("big5"))
    u8 = WORK + "/utf8.txt"; open(u8, "w", encoding="utf-8").write((head + "2,M701,UTF8名稱,,位\n").replace(",", "\t"))
    tab(P, "set"); btn(P.locator("#page"), "匯入 Excel／文字").click(); do_import(P, "names", b5, plc="印刷機")
    btn(P.locator("#page"), "匯入 Excel／文字").click(); do_import(P, "names", u8, plc="印刷機")
    btn(P.locator("#page"), "匯入 Excel／文字").click(); do_import(P, "names", text=(head + "3,M702,貼上的名稱,,位\n").replace(",", "\t"), plc="印刷機")
    names = [n["name"] for n in project()["names"]]; assert {"大五碼名稱", "UTF8名稱", "貼上的名稱"} <= set(names), names
    btn(P.locator("#page"), "匯入 Excel／文字").click(); do_import(P, "names", text="序,軟元件位址,名稱\n1,M800,只剩這個\n", mode="replace", plc="印刷機")
    assert [n["name"] for n in project()["names"]] == ["只剩這個"]
    return "Big5、UTF-8、貼上皆中文正確；取代模式後名稱清單只剩 1 筆"

@test("F05", "下載範本、匯出清單，下載檔可再匯入")
def _():
    out = []
    for name in ["下載 Excel 範本", "匯出目前清單（Excel）"]:
        tab(P, "set")
        with P.expect_download() as d: btn(P.locator("#page"), name).click()
        path = WORK + f"/{len(out)}.xlsx"; d.value.save_as(path); assert zipfile.ZipFile(path).testzip() is None
        btn(P.locator("#page"), "匯入 Excel／文字").click(); fld(P, "檔案").set_input_files(path); fld(P, "預設 PLC").select_option(label="印刷機"); btn(dlg(P), "預覽").click()
        expect(dlg(P).locator("p b")).to_be_visible(); t = dlg(P).locator("p b").inner_text(); shot(P, f"F05_{len(out)}", False); out.append(f"{name}：{t}"); btn(dlg(P), "取消").click()
        shutil.copy(path, OUT + f"/download_{len(out)}.xlsx")
    assert all("有問題" not in o for o in out), out
    return "；".join(out)

@test("E01 E02", "異常清單：批量連號、插入不連續、修改、刪除；目前異常即時顯示")
def _():
    tab(P, "alm"); P.get_by_role("button", name=re.compile("異常清單")).click()
    fld(P, "起始軟元件").fill("M1000"); fld(P, "連續幾筆").fill("5"); fld(P, "名稱開頭").fill("異常"); btn(dlg(P), "批量連號加入").click(); expect(dlg(P).locator("tbody tr")).to_have_count(5)
    btn(dlg(P), "＋ 新增一筆（不連續的位址直接改）").click(); tr = dlg(P).locator("tbody tr").last; expect(tr.get_by_label("軟元件")).to_have_value("M1005")
    tr.get_by_label("軟元件").fill("M2345"); tr.get_by_label("名稱").fill("堆疊台超出上限"); tr.get_by_label("PLC").select_option(label="堆疊機")
    dlg(P).locator("tbody tr").first.get_by_label("名稱").fill("主馬達過載跳脫")
    dlg(P).get_by_role("button", name="刪除").nth(4).click(); ok(P)
    devs = [a["dev"] for a in project()["alarms"]]; assert devs == ["M1000", "M1001", "M1002", "M1003", "M2345"], (devs, project()["alarms"])
    expect(P.locator("#active")).to_contain_text("目前沒有異常")
    bit(0, M, 1000, 1); bit(1, M, 2345, 1)
    expect(P.locator(".alm")).to_have_count(2); expect(P.locator("#active")).to_contain_text("主馬達過載跳脫"); expect(P.locator("#active")).to_contain_text("堆疊台超出上限")
    expect(P.locator("#tabs [data-tab=alm]")).to_have_text("異常畫面 (2)"); shot(P, "E02_active")
    tab(P, "io"); expect(P.locator("#tabs [data-tab=alm]")).to_have_text("異常畫面 (2)")
    return "M1000~M1003 連號 + M2345（另一台）不連續；2 筆即時顯示，分頁標籤顯示 (2)"

@test("E03 E04", "異常歷史與清除所有歷史")
def _():
    tab(P, "alm"); bit(0, M, 1000, 0); expect(P.locator(".alm")).to_have_count(1)
    wait(lambda: [h for h in hist() if h["dev"] == "M1000" and h["off"] > 0], "off time")
    expect(P.locator("#history table")).to_contain_text("主馬達過載跳脫"); P.reload(); tab(P, "alm"); expect(P.locator("#history table")).to_contain_text("未解除"); shot(P, "E03_history")
    btn(P.locator("#page"), "清除所有歷史").click(); ok(P, "確定")
    expect(P.locator("#history")).to_contain_text("沒有歷史訊息"); assert hist() == []; expect(P.locator(".alm")).to_have_count(1); shot(P, "E04_cleared")
    bit(1, M, 2345, 0); time.sleep(.6); assert hist() == []
    return "歷史有發生/解除時間；清除後歷史為空，仍在發生中的異常照常顯示"

@test("E05", "復歸按鈕（多顆、按住才 ON）")
def _():
    tab(P, "alm"); P.get_by_role("button", name="✎ 復歸按鈕設定").click()
    for k, (n, plc, dev) in enumerate([("異常復歸", "印刷機", "M100"), ("堆疊復歸", "堆疊機", "M101")]):
        btn(dlg(P), "＋ 新增按鈕").click(); tr = dlg(P).locator("tbody tr").nth(k)
        tr.get_by_label("按鈕名稱").fill(n); tr.get_by_label("PLC").select_option(label=plc); tr.get_by_label("軟元件").fill(dev)
    ok(P); bit(0, M, 100, 0); bit(1, M, 101, 0)
    for n, i, num in [("異常復歸", 0, 100), ("堆疊復歸", 1, 101)]:
        x, y = center(P, n); P.mouse.move(x, y); P.mouse.down(); wait(lambda: bit(i, M, num), "on"); P.mouse.up(); wait(lambda: not bit(i, M, num), "off")
    return "兩顆復歸鈕分別寫到兩台 PLC 的 M100/M101，按住 ON 放開 OFF"

@test("E06", "沒開網頁時仍記錄異常")
def _():
    P.goto("about:blank")
    try:
        time.sleep(1); bit(0, M, 1002, 1); time.sleep(1.5); bit(0, M, 1002, 0); time.sleep(1.5)
        h = [h for h in hist() if h["dev"] == "M1002"]; assert h and h[0]["off"] > h[0]["on"], h
    finally:
        P.goto(BASE); expect(P.locator("#time")).not_to_be_empty()
    tab(P, "alm"); expect(P.locator("#history table")).to_contain_text("M1002")
    return "網頁關閉期間 M1002 ON→OFF，歷史有紀錄"

@test("C10 D08", "模糊搜尋名稱/位址並跳到位置")
def _():
    tab(P, "set"); s = P.locator("#search"); res = P.locator("#results")
    s.fill("吸馬"); expect(res).to_contain_text("吸風馬達"); shot(P, "C10_results", False); res.locator("button").first.click()
    expect(row(P, "M500")).to_be_visible(); expect(row(P, "M500")).to_have_class(re.compile("flash")); shot(P, "C10_jumped", False)
    s.fill("x105"); res.locator("button").first.click(); expect(P.locator(".group h2").first).to_contain_text("X100"); expect(row(P, "X105")).to_have_class(re.compile("flash"))
    s.fill("後擋"); res.locator("button", has_text="手動").first.click(); expect(P.locator(".mrow.flash")).to_have_count(1); shot(P, "D08_manual", False)
    s.fill("超出上限"); res.locator("button").first.click(); expect(dlg(P).locator("tr.flash")).to_have_count(1); btn(dlg(P), "取消").click()
    s.fill("zzzz不存在"); expect(res).to_contain_text("找不到"); s.fill("")
    return "「吸馬」找到吸風馬達、「x105」跳到 X100 頁並標示、手動與異常項目也找得到"

@test("G01 G02", "專案新增、改名、複製、切換、刪除")
def _():
    orig = project(); n = len(orig["ioPages"])
    P.locator("#projBtn").click(); fld(P, "名稱").fill("印刷機系統"); btn(dlg(P), "改名").click(); expect(P.locator("dialog")).to_have_count(0)
    P.locator("#projBtn").click(); btn(dlg(P), "複製目前專案").click(); expect(P.locator("dialog")).to_have_count(0)
    assert project()["name"] == "印刷機系統 複製" and len(project()["ioPages"]) == n
    tab(P, "io"); P.get_by_role("button", name="✎ 編輯本頁").click(); btn(dlg(P), "刪除本頁").click(); ok(P, "確定")
    while P.locator("dialog").count(): P.keyboard.press("Escape")
    assert len(project()["ioPages"]) == n-1; shot(P, "G02_copy")
    P.locator("#projSel").select_option(label="印刷機系統"); wait(lambda: project()["name"] == "印刷機系統", "switch"); assert len(project()["ioPages"]) == n, "original changed"
    P.locator("#projBtn").click(); fld(P, "名稱").fill("糊箱機系統"); btn(dlg(P), "用此名稱新增空白專案").click(); expect(P.locator("dialog")).to_have_count(0)
    tab(P, "io"); expect(P.locator("#page")).to_contain_text("還沒有設定 PLC"); expect(P.locator("#chips .chip")).to_have_count(0); shot(P, "G01_new_empty")
    P.locator("#projBtn").click(); btn(dlg(P), "刪除目前專案").click(); btn(dlg(P), "確定").click()
    wait(lambda: len(get(BASE + "/api/state")["projects"]) == 2, "deleted")
    while P.locator("dialog").count(): P.keyboard.press("Escape")
    P.locator("#projSel").select_option(label="印刷機系統"); wait(lambda: project()["name"] == "印刷機系統", "back")
    expect(P.locator("#chips .chip")).to_have_count(3)
    return "改名、複製（改複製版不影響原本）、切換、新增空白、刪除皆正常"

@test("G03 G04", "勾選頁面匯出；匯入成新專案與併入")
def _():
    P.locator("#projBtn").click(); btn(dlg(P), "匯出（可勾選頁面）").click()
    boxes = dlg(P).locator("input[type=checkbox]")
    for k in range(boxes.count()): boxes.nth(k).uncheck()
    for label in ["IO 頁：X0～X37", "手動頁：送紙部"]: dlg(P).locator("label", has_text=label).locator("input").check()
    shot(P, "G03_choose", False)
    with P.expect_download() as d: btn(dlg(P), "匯出").click()
    f = WORK + "/sel.plcproj.json"; d.value.save_as(f); j = json.load(open(f, encoding="utf-8"))
    assert [g["name"] for g in j["ioPages"]] == ["X0～X37"] and [g["name"] for g in j["manual"]] == ["送紙部"] and j["alarms"] == [] and [p["name"] for p in j["plcs"]] == ["印刷機"], j
    shutil.copy(f, OUT + "/export_sample.plcproj.json")
    P.locator("#projBtn").click(); btn(dlg(P), "匯入專案檔").click(); fld(P, "檔案").set_input_files(f); fld(P, "新專案名稱").fill("堆疊機系統"); expect(dlg(P).locator("input[type=checkbox]").first).to_be_visible(); assert fld(P, "新專案名稱").input_value() == "堆疊機系統"; ok(P, "匯入")
    p = project(); assert p["name"] == "堆疊機系統" and len(p["ioPages"]) == 1 and len(p["manual"]) == 1; shot(P, "G04_new")
    P.locator("#projBtn").click(); btn(dlg(P), "匯入專案檔").click(); fld(P, "檔案").set_input_files(f); fld(P, "方式").select_option("merge"); ok(P, "匯入")
    p = project(); assert len(p["ioPages"]) == 2 and len(p["plcs"]) == 1
    P.locator("#projBtn").click(); btn(dlg(P), "匯入專案檔").click(); fld(P, "檔案").set_input_files(f); expect(fld(P, "新專案名稱")).to_have_value("印刷機系統"); ok(P, "匯入")
    assert project()["name"] == "印刷機系統 (2)", project()["name"]
    P.locator("#projBtn").click(); btn(dlg(P), "刪除目前專案").click(); btn(dlg(P), "確定").click(); wait(lambda: len(get(BASE + "/api/state")["projects"]) == 3, "cleanup")
    while P.locator("dialog").count(): P.keyboard.press("Escape")
    P.locator("#projSel").select_option(label="印刷機系統"); wait(lambda: project()["name"] == "印刷機系統", "back")
    return "只勾 1 個 IO 頁與 1 個手動頁：匯出檔只含這兩頁及用到的 PLC；匯入新專案、併入皆正常；先打的名稱不會被檔案蓋掉、同名自動加 (2)"

@test("G05", "自動存檔、重開還在、自動備份")
def _():
    global app
    before = project(); app.kill(); time.sleep(.5); app = start_app(); after = project()
    assert before == after and os.listdir(DATA + "/備份"); P.reload(); expect(P.locator("#projSel option")).to_have_count(3)
    return f"重開後資料完全相同；備份檔 {len(os.listdir(DATA + '/備份'))} 份"

@test("A10 A11", "日期時間與版本號")
def _():
    now = time.localtime()
    expect(P.locator("#date")).to_contain_text(time.strftime("%Y/%m/%d", now)); a = P.locator("#time").inner_text(); time.sleep(1.2); b = P.locator("#time").inner_text()
    assert a != b and re.match(r"\d\d:\d\d:\d\d", b); expect(P.locator("#ver")).to_have_text("v1.0.0")
    bb = P.locator("#clock").bounding_box(); assert bb["x"] + bb["width"] > 1300 and bb["y"] < 60
    return f"右上角 {P.locator('#date').inner_text()} {b}，時間會走；版本 v1.0.0"

@test("A02", "區網網址＋QR，用區網 IP 開啟")
def _():
    tab(P, "set"); nets = get(BASE + "/api/net"); assert nets, "no LAN address"
    expect(P.locator(".qr svg").first).to_be_visible(); P.locator(".qr").first.screenshot(path=OUT + "/screenshots/A02_qr.png")
    url = nets[0]["url"]; q = newpage(viewport={"width": 390, "height": 844}, has_touch=True, is_mobile=True)
    q.goto(url); expect(q.locator("#chips .chip")).to_have_count(3); shot(q, "A02_lan", False); q.context.close()
    return f"用區網網址 {url} 開啟成功、看得到 3 台 PLC；QR 圖有顯示"

@test("H02", "手機版面不超寬、手指按住操作")
def _():
    q = newpage(viewport={"width": 390, "height": 844}, has_touch=True, is_mobile=True, device_scale_factor=2)
    expect(q.locator("#chips .chip")).to_have_count(3)
    widths = {}
    for k in ["io", "man", "alm", "custom", "set"]:
        tab(q, k); time.sleep(.6); widths[k] = q.evaluate("document.documentElement.scrollWidth"); shot(q, "H02_phone_" + k, False)
    tab(q, "man"); btn(q.locator(".quick"), "送紙部").click(); x, y = center(q, "送紙後擋板 ＋")
    cdp = q.context.new_cdp_session(q); cdp.send("Input.dispatchTouchEvent", {"type": "touchStart", "touchPoints": [{"x": x, "y": y}]})
    wait(lambda: bit(0, M, 200), "touch on"); time.sleep(1.5); assert bit(0, M, 200); cdp.send("Input.dispatchTouchEvent", {"type": "touchEnd", "touchPoints": []}); wait(lambda: not bit(0, M, 200), "touch off")
    for k, sel in [("io", "匯入 Excel"), ("man", "＋ 新增一列")]:
        tab(q, k); btn(q.locator("#page"), sel).click(); widths["dialog_" + k] = dlg(q).evaluate("d=>d.getBoundingClientRect().width"); shot(q, "H02_phone_dialog_" + k, False); btn(dlg(q), "取消").click()
    def pop(key, open_it):
        open_it(); d = dlg(q); expect(d).to_be_visible(); time.sleep(.3)
        widths[key] = d.evaluate("d=>d.querySelector('.body').scrollWidth - d.querySelector('.body').clientWidth + 390"); shot(q, "H02_phone_dlg_" + key, False)
        btn(d, "取消").click() if d.get_by_role("button", name="取消", exact=True).count() else q.keyboard.press("Escape")
        expect(q.locator("dialog")).to_have_count(0)
    tab(q, "io"); pop("editio", lambda: q.get_by_role("button", name="✎ 編輯本頁").click()); pop("batch", lambda: btn(q.locator("#page"), "＋ 批量新增").click())
    btn(q.locator("#page"), "顯示強制按鈕").click(); shot(q, "H02_phone_force", True); widths["force"] = q.evaluate("document.documentElement.scrollWidth")
    tab(q, "alm"); pop("alarmlist", lambda: q.get_by_role("button", name=re.compile("異常清單")).click()); pop("reset", lambda: q.get_by_role("button", name="✎ 復歸按鈕設定").click())
    tab(q, "set"); pop("plc", lambda: btn(q.locator("#page"), "＋ 新增 PLC").click()); pop("project", lambda: q.locator("#projBtn").click())
    tab(q, "man"); btn(q.locator(".quick"), "型態").click(); shot(q, "H02_phone_types", True); r = q.locator(".mrow .val").first; pop("value", lambda: r.click())
    pop("manpage", lambda: q.get_by_role("button", name="✎ 頁面改名／排序／刪除").click())
    q.context.close(); assert all(v <= 390 for v in widths.values()), widths
    return f"390px 手機畫面：手指按住/放開有效；各畫面寬度 {widths}"

@test("H01", "電腦版面：各分頁不超寬")
def _():
    widths = {}
    for k in ["io", "man", "alm", "custom", "set"]:
        tab(P, k); time.sleep(.6); widths[k] = P.evaluate("document.documentElement.scrollWidth"); shot(P, "H01_pc_" + k)
    assert all(v <= 1366 for v in widths.values()), widths
    return str(widths)

@test("H03", "自訂畫面分頁顯示尚未完成")
def _():
    tab(P, "custom"); expect(P.locator("#page")).to_contain_text("此功能還沒做"); return "點開顯示「此功能還沒做（第二版）」"

@test("B08", "封包與第三方函式庫 pymcprotocol 逐位元組比對")
def _():
    import pymcprotocol
    out = []
    for plc, fx, i, code, num, ref in [("印刷機", True, 0, M, 100, "M100"), ("堆疊機", False, 1, D, 0, "D0")]:
        sim(i, "clearframes"); c = pymcprotocol.Type3E(plctype="iQ-R" if False else "Q"); c.connect("127.0.0.1", 5010+i)
        if ref == "M100":
            c.batchread_bitunits("M100", 8); c.batchwrite_bitunits("M100", [1]); c.batchwrite_bitunits("M100", [0])
        else:
            c.batchread_wordunits("D0", 4); c.batchwrite_wordunits("D0", [1234])
            assert c.batchread_wordunits("D0", 1) == [1234]
        c.close(); out += sim(i, "frames")
    st = get(BASE + "/api/state")["project"]; ids = {p["name"]: p["id"] for p in st["plcs"]}
    def post(u, body): urllib.request.urlopen(urllib.request.Request(BASE + u, json.dumps(body).encode(), {"X-App": "plcmonitor", "Content-Type": "application/json"})).read()
    sim(0, "clearframes"); bit(0, M, 100, 0); post("/api/toggle", {"PLC": ids["印刷機"], "Dev": "M100"})
    mine = [f for f in sim(0, "frames") if f[22:26] == "0114"]
    ref = [f for f in out if f[22:26] == "0114" and f.endswith("10")]
    norm = lambda f: f[:18] + "xxxx" + f[22:]   # monitoring timer differs
    assert mine and ref and norm(mine[0]) == norm(ref[0]), (mine, ref)
    return f"寫 M100=ON：本程式 {mine[0]}；pymcprotocol {ref[0]}（僅監視計時器欄可不同）"

@test("A13", "其他網站無法透過瀏覽器操作本程式；非區網 Host 拒絕")
def _():
    codes = []
    for req in [urllib.request.Request(BASE + "/api/toggle", b"{}"), urllib.request.Request(BASE + "/api/state", headers={"Host": "evil.example.com"})]:
        try: urllib.request.urlopen(req); codes.append(200)
        except urllib.error.HTTPError as e: codes.append(e.code)
    assert codes == [403, 403], codes; return "缺少程式標頭的寫入、外部網域 Host 皆 403"

@test("B02 B04", "字元軟元件 R、SD、SW 與 S 位元；網路種類選項")
def _():
    tab(P, "io"); btn(P.locator("#page"), "＋ 空白頁").click(); fld(P, "頁面名稱").fill("其他軟元件2")
    cases = [("S12", 152, 12, None), ("R10.2", 175, 10, 4), ("SD5.0", 169, 5, 1), ("SW1A.1", 181, 26, 2), ("ZR100.3", 176, 100, 8)]
    for k, (dev, *_x) in enumerate(cases):
        btn(dlg(P), "＋ 新增一點").click(); dlg(P).locator("tbody tr").nth(k).get_by_label("軟元件").fill(dev)
    ok(P)
    for dev, code, num, val in cases:
        if val is None: bit(0, code, num, 1)
        else: word(0, code, num, val)
        lamp(P, dev, "ON")
    shot(P, "B02_words")
    tab(P, "set"); P.locator("tr", has_text="堆疊機").get_by_role("button", name="編輯").click()
    opts = " ".join(fld(P, "遠端 IO").locator("option").all_inner_texts()); shot(P, "B04_types", False); btn(dlg(P), "取消").click()
    for t in ["IE Field", "IEF Basic", "IE TSN", "EtherCAT"]: assert t.replace(" ", "") in opts.replace(" ", ""), opts
    return "S12、R10.2、SD5.0、SW1A.1、ZR100.3 皆讀到 ON；網路種類選項：" + opts

@test("F03", "匯入到異常表（附加、取代）；IO 頁與手動頁的取代")
def _():
    head = "序,PLC,軟元件位址,名稱\n"
    def imp(target, text, mode, head=head):
        tab(P, "set"); btn(P.locator("#page"), "匯入 Excel／文字").click()
        do_import(P, target, text=head + text, mode=mode, page="取代測試" if target == "man" else None)
    saved = project()
    n = len(saved["alarms"]); imp("alarm", "90,印刷機,M3000,匯入的異常\n", "append")
    assert len(project()["alarms"]) == n + 1
    bit(0, M, 3000, 1); tab(P, "alm"); expect(P.locator("#active")).to_contain_text("匯入的異常"); shot(P, "F03_alarm"); bit(0, M, 3000, 0)
    imp("alarm", "1,印刷機,M3001,只剩這筆\n", "replace"); assert [a["name"] for a in project()["alarms"]] == ["只剩這筆"]
    imp("io", "1,印刷機,M3100,取代後唯一IO\n", "replace"); io = project()["ioPages"]; assert [pt["name"] for g in io for pt in g["points"]] == ["取代後唯一IO"], io
    tab(P, "io"); expect(P.locator(".pt")).to_have_count(1); shot(P, "F03_io_replace")
    mh = "序,PLC,＋軟元件,名稱\n"; imp("man", "1,印刷機,M3200,取代前\n", "append", mh); imp("man", "1,印刷機,M3201,取代後\n", "replace", mh)
    man = [g for g in project()["manual"] if g["name"] == "取代測試"]; assert len(man) == 1 and [r["name"] for r in man[0]["rows"]] == ["取代後"], man
    return "異常表附加後 M3000 ON 即顯示；取代後異常只剩 1 筆、IO 只剩 1 點、手動頁只剩新資料"

@test("G03", "匯出全部勾選：PLC、IO、手動、異常、復歸、名稱庫都帶走")
def _():
    src = project(); P.locator("#projBtn").click(); btn(dlg(P), "匯出（可勾選頁面）").click()
    for box in dlg(P).locator("input[type=checkbox]").all(): box.check()
    shot(P, "G03_all", False)
    with P.expect_download() as d: btn(dlg(P), "匯出").click()
    f = WORK + "/all.plcproj.json"; d.value.save_as(f); j = json.load(open(f, encoding="utf-8"))
    got = {k: len(j[k]) for k in ["plcs", "ioPages", "manual", "alarms", "resets", "names"]}
    want = {k: len(src[k]) for k in got}; assert got == want and all(got.values()), (got, want)
    while P.locator("dialog").count(): P.keyboard.press("Escape")
    return f"匯出內容筆數與專案一致：{got}"

@test("H04", "結束程式按鈕（會先放開按住的輸出）")
def _():
    q = newpage(viewport={"width": 390, "height": 844}); tab(q, "alm"); x, y = center(q, "異常復歸"); q.mouse.move(x, y); q.mouse.down(); wait(lambda: bit(0, M, 100), "held")
    tab(P, "set"); btn(P.locator("#page"), "結束程式").click(); ok(P, "確定")
    wait(lambda: app.poll() is not None, "exit"); expect(P.locator(".banner")).to_contain_text("連線途中斷線")
    assert not bit(0, M, 100), "M100 left ON after quit"; q.context.close()
    return f"手機按住復歸鈕時在電腦按結束：程式結束（代碼 {app.returncode}），M100 已寫回 OFF"

browser.close(); pw.stop()
for p in procs:
    if p.poll() is None: p.kill()
listed = re.findall(r"^([A-H]\d\d) ", open(os.path.join(os.path.dirname(__file__), "..", "docs", "features.md"), encoding="utf-8").read(), re.M)
done = {i for r in results for i in r["ids"].split()}
missing = [i for i in listed if i not in done]
bad = [r for r in results if r["result"] != "通過"]
with open(OUT + "/report.md", "w", encoding="utf-8") as f:
    f.write(f"# 測試結果（{sys.platform}，{time.strftime('%Y-%m-%d %H:%M')}）\n\n測試 {len(results)} 組，失敗 {len(bad)} 組；清單 {len(listed)} 項，未測到：{missing or '無'}；網頁程式錯誤：{errors or '無'}\n\n| 編號 | 項目 | 結果 | 證據 |\n|---|---|---|---|\n")
    for r in results: f.write(f"| {r['ids']} | {r['title']} | {r['result']} | {r['evidence'].replace('|', '/').replace(chr(10), ' ')} |\n")
json.dump(results, open(OUT + "/results.json", "w", encoding="utf-8"), ensure_ascii=False, indent=1)
print(f"\n{len(results)} groups, {len(bad)} failed, missing={missing}, pageerrors={errors}")
sys.exit(1 if bad or missing or errors else 0)
