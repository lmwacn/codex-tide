// node testdata/monitor.cjs <Chrome 或 Edge 可执行文件路径>
const fs = require("node:fs");
const path = require("node:path");
const {pathToFileURL} = require("node:url");
const {tmpdir} = require("node:os");
const {execFileSync} = require("node:child_process");

function run() {
  const $ = selector => document.querySelector(selector);
  const check = (ok, message) => { if (!ok) throw Error(message); };
  const control = action => $('[data-action="'+action+'"]');
  const click = (node,expected) => {
    const before=window.sent.length;
    node.click();
    check(window.sent.length===before+1 && window.sent.at(-1)===expected,"操作错误 "+expected);
  };
  const account = {name:"a",label:"甲",five_hour:{label:"5 小时",remaining:"35%"},weekly:{label:"周额度",remaining:"90%"}};
  const panel = {source:"local",magpie_available:true,
    accounts:[{...account,actions:[{title:"使用重置卡",action:"reset-use:a"}]}],
    reset:{enabled:false,mode:"expiry",minutes:120,threshold:10},settings:[{title:"同步本地项目",action:"sync"}]};
  const widget={style:"ring",hidden:false,locked:false,appearance:"readable"};
  const update=()=>window.tideReceive({panel,widget});
  update();
  check($(".grip") && $(".meters").textContent.includes("35%") && $(".meters").textContent.includes("90%"),"账号或额度展示不完整");
  $(".more").click();
  click($("#popup button:last-child"),"reset-use:a");
  panel.additions=[{title:"导入账号",action:"import"}];
  panel.accounts.push({name:"b",label:"乙",actions:[{title:"置顶",action:"select:b"}]});
  update();
  $("#primary").click();
  click($("#popup button"),"import");
  click(control("select:b"),"select:b");
  $(".grip").dispatchEvent(new KeyboardEvent("keydown",{key:"ArrowDown"}));
  check(window.sent.at(-1)==='reorder:["b","a"]',"账号排序未保存");
  click($("#settings"),"inspect-settings");
  click($("#primary"),"dashboard");
  click(control("sync"),"sync");
  for(const op of ["widget-left","widget-right","widget-lock","widget-toggle"])click(control(op),op);
  const style=$('select[aria-label="悬浮球样式"]');
  check(style.value==="widget-ring","圆环默认设置错误");
  style.value="widget-minimal";
  style.onchange();
  check(window.sent.at(-1)==="widget-minimal","极简样式未发送");
  widget.hidden=true;update();
  check(!control("widget-lock")&&control("widget-toggle").getAttribute("aria-checked")==="false","隐藏后入口未保留");
  widget.hidden=false;widget.style="capsule";update();
  check($('select[aria-label="悬浮球样式"]').value==="widget-capsule","旧版胶囊设置丢失");
  check(!control("reset-threshold") && control("reset-minutes").textContent.includes("120"),"到期模式错误");
  for (const action of ["reset-enable","reset-minutes","reset-before","reset-after","reset-force","reset-history"]) click(control(action),action);
  const mode=$('select[aria-label="使用条件"]');
  mode.value="reset-mode:smart";
  mode.onchange();
  check(window.sent.at(-1)==="reset-mode:smart","未提交智能模式");
  panel.reset.mode="smart";
  update();
  check(control("reset-minutes") && control("reset-threshold"),"智能模式错误");
  panel.reset.mode="quota";
  update();
  check(!control("reset-minutes"),"额度模式误显示到期时间");
  click(control("reset-threshold"),"reset-threshold");
  panel.reset.blocked="等待恢复";
  update();
  check(control("reset-enable").disabled && !control("reset-force") && !!control("reset-history") && $(".error").textContent==="等待恢复","未阻止无效启用");
  click(control("source:magpie"),"source:magpie");
  panel.source="magpie";
  delete panel.reset.blocked;
  panel.additions=[{title:"添加到喜鹊…",action:"magpie-add"},{title:"打开喜鹊",action:"open-magpie"}];
  panel.accounts.push({name:"c",label:"甲",magpie:true,cached:true,note:"工作区 A",
    actions:[{title:"编辑备注",action:"note:c"},{title:"清除备注",action:"clear-note:c"}]},
    {name:"d",label:"丁"},{name:"e",label:"戊"});
  update();
  check(!control("reset-enable").disabled && control("source:local").getAttribute("aria-checked")==="true","开启同步仍需保留本地重置设置");
  $("#back").click();
  check($(".grip") && !$("#source").hidden && document.querySelectorAll(".account").length===5,"应合并展示并保留拖动");
  const search=$("#search");
  search.value="工作区";
  search.oninput();
  check(document.querySelectorAll(".account").length===1 && $(".account").textContent.includes("喜鹊 · 缓存 · 工作区 A"),"同名账号应可通过备注区分");
  $(".more").click();
  click($("#popup button"),"note:c");
  $(".more").click();
  click($("#popup button:last-child"),"clear-note:c");
  search.value="";
  search.oninput();
  $("#primary").click();
  click($("#popup button"),"magpie-add");
  $("#primary").click();
  click($("#popup button:last-child"),"open-magpie");
  panel.source_error="喜鹊不可用";
  panel.magpie_available=false;
  update();
  check($(".error").textContent==="喜鹊不可用","来源错误未显示");
  click($("#settings"),"inspect-settings");
  check(!control("source:local").disabled,"喜鹊不可用时应允许关闭同步");
  click(control("source:local"),"source:local");
  panel.source="local";
  update();
  check(control("source:magpie").disabled,"未安装喜鹊时不应开启同步");
}

const dir = fs.mkdtempSync(path.join(tmpdir(),"tide-winui-"));
try {
  const read = name => fs.readFileSync(path.join(__dirname,"../winui",name),"utf8");
  const html = read("index.html")
    .replace('<link rel="stylesheet" href="style.css">',()=>'<style>'+read("style.css")+'</style>')
    .replace('<script src="app.js"></script>',()=>`<script>window.sent=[];window.tideSend=a=>window.sent.push(a)</script>
      <script>${read("app.js")}</script><script>try {(${run})();document.title="PASS"} catch(e){document.title=e.message}</script>`);
  const file = path.join(dir,"test.html");
  fs.writeFileSync(file,html);
  const result = execFileSync(process.argv[2],["--headless","--disable-gpu","--window-size=360,580","--no-first-run","--disable-background-networking",
    "--user-data-dir="+path.join(dir,"profile"),"--dump-dom",pathToFileURL(file).href],{encoding:"utf8",timeout:30000});
  if (!result.includes("<title>PASS</title>")) throw Error(result.match(/<title>(.*?)<\/title>/)?.[1] || "页面加载失败");
  console.log("PASS panel");
} finally {
  fs.rmSync(dir,{recursive:true,force:true,maxRetries:3});
}
