// node testdata/context_settings.cjs <Chrome 或 Edge 可执行文件路径>
const fs = require("node:fs");
const path = require("node:path");
const {pathToFileURL} = require("node:url");
const {tmpdir} = require("node:os");
const {execFileSync} = require("node:child_process");

function run() {
  const $ = selector => document.querySelector(selector);
  const control = key => $('[data-action="compression-'+key+'"]');
  const check = (ok, message) => { if (!ok) throw Error(message); };
  const live = {id:44,model:"test-model",status:"处理中",accounts:["甲 (429)","乙"],strategy:"自动分配"};
  const rows = [live,...Array.from({length:43},(_,i)=>({id:43-i,time:"12:00",status:"HTTP 200",code:200,accounts:["甲 (200)"]}))];
  if (window.tideHistory) {
    window.tideReceive({routes:null});
    check($("main .empty") && $("header").hidden && $("footer").hidden, "独立日志窗口应隐藏主面板");
    window.tideReceive({routes:rows});
    check(document.querySelectorAll(".request").length===44,"遗漏日志");
    $(".request button").click();
    check($(".details").textContent.includes("甲 (429) → 乙"), "缺少详细路径");
    $("main").scrollTop=300;
    window.tideReceive({routes:[{...live,id:45},...rows]});
    check($("main").scrollTop>300 && $('[data-id="44"] .details'), "新请求破坏了滚动或展开状态");
    dispatchEvent(new KeyboardEvent("keydown",{key:"Escape"}));
    check(window.sent.at(-1)==="close","无法关闭独立窗口");
    return;
  }
  const panel = {accounts:[], takeover:{},routes:rows};
  const update = (mode, model="") => {
    window.tideReceive({panel:{...panel,compression_mode:mode,compression_model:model}});
  };
  update();
  $("nav button:nth-child(2)").click();
  check($(".flow.live").textContent.includes("乙") && !$(".request"),"概览缺少分配目标或显示了日志");
  $(".requests button").click();
  check(window.sent.at(-1)==="show-routes" && $(".flow.live") && !$(".request"),"未请求独立日志窗口");
  check(!control("native") && !$("#compression-hint"), "路由仍有压缩配置");
  $("nav button:nth-child(3)").click();
  check(control("model").innerText.includes("跟随当前模型"), "默认模型错误");
  control("model").click();
  $("#popup input").value = "test-model";
  $("#popup .primary").click();
  check(window.sent.at(-1)==="gateway-compression-model:test-model", "设置模型失败");
  update("smart","test-model");
  check(control("model").innerText.includes("test-model"), "模型未刷新");
  update("smart","x".repeat(120));
  check(control("model").querySelector(".name").clientWidth>45,"模型 ID 挤占标签");
  control("model").click();
  $("#popup input").value = "";
  $("#popup .primary").click();
  check(window.sent.at(-1)==="gateway-compression-model:follow", "恢复跟随失败");
  for (const [mode,other] of [["local","native"],["native","local"]]) {
    update("smart");
    control(mode).click();
    check(window.sent.at(-1)==="gateway-compression:"+mode, "启用失败 "+mode);
    update(mode);
    check(control(mode).getAttribute("aria-checked")==="true", "状态未刷新 "+mode);
    check(!control("model") && control(other).disabled, "互斥失效 "+mode);
    control(mode).click();
    check(window.sent.at(-1)==="gateway-compression:smart", "恢复自动摘要失败");
  }
  panel.takeover.busy=true;
  update("smart");
  check(["native","local","model"].every(key=>control(key).disabled), "处理中仍可编辑");
}

const dir = fs.mkdtempSync(path.join(tmpdir(),"tide-winui-"));
try {
  const read = name => fs.readFileSync(path.join(__dirname,"../winui",name),"utf8");
  for (const history of [false,true]) {
    const html = read("index.html")
      .replace('<link rel="stylesheet" href="style.css">',()=>'<style>'+read("style.css")+'</style>')
      .replace('<script src="app.js"></script>',()=>`<script>window.tideHistory=${history};window.sent=[];window.tideSend=a=>window.sent.push(a)</script>
        <script>${read("app.js")}</script><script>try {(${run})();document.title="PASS"} catch(e){document.title=e.message}</script>`);
    const file = path.join(dir,"test.html");
    fs.writeFileSync(file,html);
    const result = execFileSync(process.argv[2],["--headless","--disable-gpu","--window-size=360,580","--no-first-run","--disable-background-networking",
      "--user-data-dir="+path.join(dir,"profile"),"--dump-dom",pathToFileURL(file).href],{encoding:"utf8",timeout:30000});
    if (!result.includes("<title>PASS</title>")) throw Error(result.match(/<title>(.*?)<\/title>/)?.[1] || "页面加载失败");
    console.log(history?"PASS log":"PASS panel");
  }
} finally {
  fs.rmSync(dir,{recursive:true,force:true,maxRetries:3});
}
