"use strict";
(() => {
  const bridge = window.chrome?.webview;
  const send = action => window.tideSend ? window.tideSend(action) : bridge.postMessage(action);
  const $ = selector => document.querySelector(selector);
  const main = $("main"), search = $("#search"), back = $("#back"), gear = $("#settings");
  const primary = $("#primary"), refresh = $("#refresh"), popup = $("#popup"), shade = $("#shade");
  const motion = matchMedia("(prefers-reduced-motion: reduce)");
  let transition;
  window.tideTransition = open => {
    transition?.cancel();
    if (motion.matches) return;
    const resting={opacity:1,transform:"translateY(0)"};
    const offset={opacity:.2,transform:"translateY(5px)"};
    transition=document.body.animate(open?[offset,resting]:[resting,offset],
      {duration:open?145:105,easing:"cubic-bezier(.22,.68,.28,1)",fill:open?"none":"forwards"});
  };
  const scroll = [0, 0];
  let page = 0, model = {}, panel = {}, dragging, anchor;
  let queued, signature, selecting = false;

  function el(tag, cls = "", text = "") {
    const node = document.createElement(tag);
    node.className = cls;
    node.textContent = text;
    return node;
  }
  function row(...nodes) {
    const box = el("div", "row");
    box.append(...nodes);
    return box;
  }
  function text(value, cls = "") {
    const node = el("span", "truncate " + cls, value);
    node.title = value;
    return node;
  }
  function button(title, cls, action, disabled = false) {
    const control = el("button", cls, title);
    control.disabled = disabled;
    if (typeof action === "function") control.onclick = () => action(control);
    else {
      control.dataset.action = action;
      control.onclick = () => send(action);
    }
    return control;
  }
  const icons = {
    refresh:"M19 5v6h-6 M19 11a8 8 0 1 0-1 6",
    power:"M12 2v10 M6 5a9 9 0 1 0 12 0",
    plus:"M12 4v16 M4 12h16",
    chart:"M3 3v18h18 M6 15l5-6 4 3 6-7",
    tick:"M4 12l5 5L20 6",
    pin:"M13 3l8 8-4 1-4 4v4l-9-9h4l4-4z M9 15l-6 6",
    grip:"M8 5h.1M16 5h.1M8 12h.1M16 12h.1M8 19h.1M16 19h.1",
    right:"M9 5l7 7-7 7",
    back:"M15 5l-7 7 7 7",
    gear:"M10 2h4l.6 2.4 2 .9L19 4l2 3-1.6 2 .6 2 2 1v3l-2.4.6-.9 2 1 2-3 2-2-1.5-2 .4-.7 2H9l-.6-2.5-2-1-2 .8-2-3 1.5-2-.5-2L1 12V9l2.5-.6 1-2-.7-2 3-2 2 1.5z M15.5 12a3.5 3.5 0 1 0-7 0 3.5 3.5 0 1 0 7 0",
    clock:"M21 12a9 9 0 1 0-18 0 9 9 0 1 0 18 0 M12 6v6l4 2",
    display:"M3 4h18v13H3z M12 17v3m-5 0h10",
    link:"M9 14l6-6m-6 1 5-5a4 4 0 0 1 6 6l-4 4M8 10l-4 4a4 4 0 0 0 6 6l5-5",
    download:"M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5",
    bar:"M2 6h20v12H2zM6 12h2m4 0h6",
    document:"M5 2h9l5 5v15H5z M14 2v6h5 M9 12h6m-6 4h6",
    move:"M12 3v18M3 12h18M9 6l3-3 3 3M9 18l3 3 3-3M6 9l-3 3 3 3M18 9l3 3-3 3"
  };
  function icon(name, filled = false) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    const path = document.createElementNS(svg.namespaceURI, "path");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    path.setAttribute("d", icons[name]);
    path.setAttribute("stroke", "currentColor");
    path.setAttribute("fill", filled ? "currentColor" : "none");
    path.setAttribute("stroke-width", name === "grip" || name === "tick" ? 3.5 : 1.8);
    path.setAttribute("stroke-linecap", "round");
    path.setAttribute("stroke-linejoin", "round");
    svg.append(path);
    return svg;
  }
  function describe(node, title) {
    node.title = title;
    node.setAttribute("aria-label", title);
    return node;
  }
  function toggle(title, checked, action, disabled) {
    const control = describe(button("", "switch", action, disabled), title);
    control.setAttribute("role", "switch");
    control.setAttribute("aria-checked", !!checked);
    return control;
  }

  // 拖动或选择菜单期间延迟刷新，避免正在操作的控件被替换。
  function drain() {
    if (!queued || anchor || dragging || selecting) return;
    const latest = queued;
    queued = null;
    update(latest);
  }
  function dismiss() {
    shade.hidden = true;
    const focus = anchor;
    anchor = null;
    popup.replaceChildren();
    focus?.focus({preventScroll:true});
    drain();
  }
  function position() {
    if (!anchor) return;
    const rect = anchor.getBoundingClientRect();
    const w = popup.offsetWidth, h = popup.offsetHeight;
    const left = Math.min(rect.left, innerWidth - w - 8);
    let top = rect.bottom + 5;
    if (top + h > innerHeight - 8) top = rect.top - h - 5;
    popup.style.left = Math.max(8, left) + "px";
    popup.style.top = Math.max(8, Math.min(innerHeight - h - 8, top)) + "px";
  }
  function openPopup(trigger, contents, title) {
    anchor = trigger;
    shade.hidden = false;
    popup.replaceChildren(contents);
    popup.setAttribute("role", "dialog");
    popup.setAttribute("aria-label", title);
    position();
    popup.querySelector("input:enabled,button:enabled,summary")?.focus({preventScroll:true});
  }
  function menu(trigger, entries) {
    const contents = document.createDocumentFragment();
    for (const entry of entries) {
      let item;
      if (entry.separator) item = el("hr");
      else if (entry.children) {
        item = el("details");
        item.append(el("summary", "", entry.title));
        for (const child of entry.children) item.append(el("div", "subitem muted", child.title));
        item.ontoggle = position;
      } else if (entry.action) {
        item = button(entry.title, entry.action.startsWith("delete:") ? "error" : "", () => {
          dismiss();
          send(entry.action);
        });
      } else item = el("div", "subitem muted", entry.title);
      if (entry.tooltip) item.title = entry.tooltip;
      contents.append(item);
    }
    openPopup(trigger, contents, trigger.title || trigger.textContent);
  }
  shade.onpointerdown = e => {if (e.target === shade) {e.preventDefault();dismiss();}};
  addEventListener("resize",position);
  addEventListener("keydown", e => {
    if (e.key === "Escape") {
      if (anchor) dismiss();
      else if (dragging) endDrag(false);
      else if (page) navigate(0);
      else if (!search.hidden && search.value) {search.value = "";search.oninput();}
      else send("close");
      e.preventDefault();
    } else if (anchor && e.key === "Tab") {
      const items = Array.from(popup.querySelectorAll("input:enabled,button:enabled,summary"));
      items[(items.indexOf(document.activeElement) + (e.shiftKey ? -1 : 1) + items.length) % items.length]?.focus();
      e.preventDefault();
    }
  });

  function cards() {return Array.from(main.querySelectorAll(".account"));}
  function moveCard(card, before) {
    if (card.nextElementSibling === before || card === before) return;
    const prior = cards().map(node => [node, node.offsetTop]);
    main.insertBefore(card, before);
    if (!motion.matches) for (const [node, top] of prior) {
      const dy = top - node.offsetTop;
      if (dy && node !== card) node.animate([{transform:"translateY("+dy+"px)"},{transform:"none"}],{duration:145,easing:"ease-out"});
    }
  }
  function saveOrder() {
    const names = cards().map(card => card.dataset.name);
    if (names.some((name,i) => name !== panel.accounts[i].name)) send("reorder:" + JSON.stringify(names));
  }
  function endDrag(save) {
    if (!dragging) return;
    const {card,copy} = dragging;
    dragging = null;
    card.classList.remove("dragging");
    copy.remove();
    if (save) saveOrder();
    else render();
    drain();
  }
  function setupGrip(grip, card) {
    grip.onkeydown = e => {
      if (!["ArrowDown","ArrowUp"].includes(e.key)) return;
      e.preventDefault();
      if (e.key === "ArrowUp" && card.previousElementSibling?.querySelector(".grip"))
        moveCard(card,card.previousElementSibling);
      if (e.key === "ArrowDown" && card.nextElementSibling)
        moveCard(card,card.nextElementSibling.nextElementSibling);
      grip.focus();
      saveOrder();
    };
    grip.onpointerdown = e => {
      if (e.button || dragging) return;
      const rect = card.getBoundingClientRect();
      const copy = card.cloneNode(true);
      copy.classList.add("drag-copy");
      copy.inert = true;
      Object.assign(copy.style,{width:rect.width+"px",left:rect.left+"px",top:rect.top+"px"});
      document.body.append(copy);
      card.classList.add("dragging");
      dragging = {card,copy,offset:e.clientY - rect.top};
      main.setPointerCapture(e.pointerId);
    };
  }
  main.onpointermove = e => {
    if (!dragging) return;
    const {card,copy,offset} = dragging;
    copy.style.top = e.clientY - offset + "px";
    const bounds = main.getBoundingClientRect();
    if (e.clientY < bounds.top+25) main.scrollTop -= 10;
    if (e.clientY > bounds.bottom-25) main.scrollTop += 10;
    const next = cards().find(node => node !== card && node.querySelector(".grip") &&
      main.offsetTop + node.offsetTop - main.scrollTop + node.offsetHeight/2 > e.clientY);
    moveCard(card,next || null);
  };
  main.onpointerup = () => endDrag(true);
  main.onlostpointercapture = () => endDrag(false);
  addEventListener("blur", () => {endDrag(false);if (anchor) dismiss();});

  function meter(win, unavailable) {
    const cell = el("div","meter " + (win?.level || ""));
    const period = win?.label === "周额度" ? "本周" : win?.label === "月额度" ? "本月" : win?.label;
    const head = row(text(period ? period + "剩余" : unavailable ? "额度暂不可用" : "暂无额度"),el("b","",win?.remaining || "—"));
    const track = el("div","track"), fill = el("i");
    fill.style.width = Math.min(100,Math.max(0,(win?.fraction || 0)*100)) + "%";
    track.append(fill);
    const reset = el("div","reset truncate",win?.reset_countdown);
    if (win?.reset) reset.title = win.reset + " 重置";
    cell.append(head,track,reset);
    return cell;
  }
  function accountCard(a, filtered) {
    const card = el("article","card account" + (a.active ? " active" : ""));
    card.dataset.name = a.name;
    const head = row();
    head.classList.add("head");
    if (!a.selected && !filtered) {
      const grip = describe(el("button","icon grip"),"拖动或按上下键调整顺序");
      grip.append(icon("grip"));
      setupGrip(grip,card);
      head.append(grip);
    }
    if (a.active) {
      const tick = describe(el("span","tick"),"当前登录");
      tick.append(icon("tick"));
      head.append(tick);
    }
    const name = el("strong","truncate"+(a.auth_required ? " error" : ""),a.label);
    name.title = a.label;
    head.append(name);
    if (a.plan) head.append(text(a.plan,"plan" + (a.plan === "PLUS" ? " plus" : "")));
    const actions = (a.actions || []).filter(e => e.action);
    const has = op => actions.some(e => e.action.startsWith(op+":"));
    if (a.selected || has("select")) {
      const pin = a.selected ? el("span","icon pinned") : button("","icon","select:"+a.name);
      pin.append(icon("pin",a.selected));
      head.append(describe(pin,a.selected ? "已置顶" : "置顶并显示此账号的额度"));
    }
    const entries = actions.filter(e => !e.action.startsWith("select:") && !((a.auth_required || a.resume_auth) && e.action.startsWith("reauthorize:")));
    if (a.detail?.length) {
      if (entries.length) entries.push({separator:true});
      entries.push(...a.detail);
    }
    if (entries.length) {
      const more = button("•••","icon more",trigger => menu(trigger,entries));
      head.append(describe(more,a.label+" 的更多操作"));
    }
    if ((a.auth_required || a.resume_auth) && has("reauthorize"))
      head.append(button(a.resume_auth ? "继续授权" : "重新授权","login error",
        (a.resume_auth ? "reopen-login:" : "reauthorize:")+a.name,!a.resume_auth && panel.account_busy));
    card.append(head);
    const summary = [a.magpie && "喜鹊", a.cached && "缓存", a.auth_required && "需重新授权", a.note].filter(Boolean).join(" · ");
    if (summary) {
      const subtitle = el("div","muted truncate",summary);
      subtitle.title = summary;
      card.append(subtitle);
    }
    const meters = el("div","meters");
    if (a.five_hour && a.weekly) meters.append(meter(a.five_hour),meter(a.weekly));
    else {
      const single = meter(a.summary,a.unavailable);
      single.classList.add("wide");
      meters.append(single);
    }
    const other = (a.other || []).slice(a.five_hour || a.weekly ? 0 : 1);
    for (const [i,win] of other.entries()) {
      const extra = meter(win);
      if (i%2===0 && i===other.length-1) extra.classList.add("wide");
      meters.append(extra);
    }
    card.append(meters);
    if (a.card_hint) {
      const hint = el("div","credit muted truncate",a.card_hint);
      hint.title = a.card_tooltip || a.card_hint;
      card.append(hint);
    }
    return card;
  }
  function accounts() {
    if (panel.source_error) main.append(el("p","hint error",panel.source_error));
    const q = search.value.trim().toLowerCase();
    const result = (panel.accounts || []).filter(a => !q || [a.label,a.note,a.plan].some(s => s?.toLowerCase().includes(q)));
    if (!result.length) main.append(el("p","empty",q ? "没有匹配的账号" : "暂无账号"));
    for (const a of result) main.append(accountCard(a,!!q));
  }

  function setting(name, symbol, control, state) {
    const node = typeof control === "string" || typeof control === "function" ?
      button("","row setting",control) : row();
    node.classList.add("setting");
    node.append(icon(symbol),text(name,"name"));
    if (state) node.append(text(state,"muted"));
    if (node.tagName === "BUTTON") node.append(icon("right"));
    else if (control) node.append(control);
    return node;
  }
  function group(title,...entries) {
    const section = el("section","card settings");
    section.append(...entries);
    main.append(el("h3","group",title),section);
  }
  function select(title,options,selected) {
    const node = describe(el("select"),title);
    for (const [value,label] of options) node.add(new Option(label,value,false,value===selected));
    node.onpointerdown = () => {selecting=true;};
    node.onblur = () => {selecting=false;drain();};
    node.onchange = () => {const value=node.value;node.value=selected;selecting=false;send(value);drain();};
    return node;
  }
  function settings() {
    const prefs = panel.preferences || {};
    const entries = (panel.settings || []).flatMap(item => item.children || [item]);
    const action = op => entries.find(item => item.action===op);
    const magpie = panel.source==="magpie";
    const source = toggle("同步喜鹊账号",magpie,magpie?"source:local":"source:magpie",!magpie && !panel.magpie_available);
    group("账号",setting("同步喜鹊账号","refresh",source));
    if (panel.source_error) main.append(el("p","hint error",panel.source_error));
    else if (!panel.magpie_available) main.append(el("p","hint muted","未检测到喜鹊，本地账号可正常使用。"));
    else if (magpie) main.append(el("p","hint muted","喜鹊额度快照与本地账号一起显示，备注仅保存在 Tide。刷新时可能同时查询喜鹊的其他服务额度。"));
    if (panel.reset) resetSettings(panel.reset);
    const general = [];
    if (action("sync")) general.push(setting(action("sync").title,"refresh","sync"));
    if (action("balance")) general.push(setting("胶囊及托盘显示点数","bar",toggle("胶囊及托盘显示点数",action("balance").checked,"balance")));
    const startup = prefs.startup==="已开启";
    general.push(startup || prefs.startup==="已关闭" ?
      setting("登录时启动","power",toggle("登录时启动",startup,startup?"startup-off":"startup-on")) :
      setting("登录时启动","power",null,prefs.startup || "检测中…"));
    group("通用",...general);
    const widget = model.widget;
    if (widget) {
      const controls=[setting("显示悬浮球","bar",toggle("显示悬浮球",!widget.hidden,"widget-toggle"))];
      if (!widget.hidden) {
        const style = select("悬浮球样式",[["widget-ring","圆环"],["widget-capsule","胶囊"],["widget-minimal","极简"]],
          "widget-"+widget.style);
        const position = row(button("屏幕左侧","link","widget-left"),button("右侧","link","widget-right"));
        const appearance = select("悬浮球透明度",[["widget-readable","清晰"],["widget-translucent","半透明"]],
          widget.appearance==="translucent"?"widget-translucent":"widget-readable");
        controls.push(setting("样式","bar",style),setting("透明度","bar",appearance),
          setting("固定当前位置","move",toggle("固定当前位置",widget.locked,"widget-lock")),
          setting("移动到","display",position));
      }
      group("悬浮球",...controls);
    }
    group("关于 Tide",setting("检查更新","download","check-release:1.0","v1.0"),setting("GitHub","link","github"));
  }

  function resetSettings(r) {
    const enabled = toggle("自动使用重置卡",r.enabled,"reset-enable",!!r.blocked && !r.enabled);
    const rows = [setting("自动使用重置卡","refresh",enabled)];
    if (!r.blocked) {
      const mode = select("使用条件",[["reset-mode:expiry","即将到期"],["reset-mode:quota","额度不足"],["reset-mode:smart","智能"]],"reset-mode:"+r.mode);
      rows.push(setting("使用条件","bar",mode));
      if (r.mode!=="quota") rows.push(setting("到期前","clock","reset-minutes",r.minutes+" 分钟"));
      if (r.mode!=="expiry") rows.push(setting("剩余额度不高于","chart","reset-threshold",r.threshold+"%"));
      rows.push(setting("最后 30 分钟强制使用","clock",toggle("最后 30 分钟强制使用",r.force,"reset-force")),
        setting("使用前通知","document",toggle("使用前通知",r.notify_before,"reset-before")),
        setting("使用后通知","document",toggle("使用后通知",r.notify_after,"reset-after")));
    }
    rows.push(setting("使用记录","document","reset-history"));
    group("重置卡",...rows);
    if (r.blocked) main.append(el("p","hint error",r.blocked));
    else if (r.mode==="smart") main.append(el("p","hint muted","额度达到阈值时使用，或在临近到期且剩余额度低于 50% 时使用。"));
  }
  function navigate(next) {
    if (dragging || page===next) return;
    scroll[page] = main.scrollTop;
    page=next;
    back.hidden=!page;
    gear.hidden=!!page;
    $("h1").textContent=page?"设置":"Tide";
    main.setAttribute("aria-label",page?"设置":"账号");
    render(scroll[page]);
    (page?back:gear).focus({preventScroll:true});
    if (!motion.matches) main.animate([{opacity:.35},{opacity:1}],{duration:160,easing:"ease-out"});
    if (page) send("inspect-settings");
  }
  function render(offset=main.scrollTop) {
    if (!model.panel) return;
    const focus = document.activeElement?.dataset.action;
    const count = panel.accounts?.length || 0;
    search.hidden = page!==0 || count<5;
    if (count<5) search.value="";
    main.replaceChildren();
    if (page) settings(); else accounts();
    main.scrollTop=offset;
    if (focus) Array.from(main.querySelectorAll("[data-action]")).find(el=>el.dataset.action===focus)?.focus({preventScroll:true});
    const magpie = panel.source==="magpie";
    $("#source").hidden = !!page || !magpie;
    primary.replaceChildren(icon(page?"chart":"plus"),page?"额度趋势":"添加账号");
    primary.onclick=()=>page ? send("dashboard") : menu(primary,panel.additions || []);
    const updated = panel.updating?"正在刷新…":panel.updated?"更新于 "+panel.updated:"";
    $("#stamp").textContent = page ? "" : [updated,panel.has_error?"部分查询失败":""].filter(Boolean).join(" · ");
  }
  function update(next) {
    if (panel.source!==next.panel.source) {
      queued=null;
      if (anchor) dismiss();
      if (dragging) endDrag(false);
      selecting=false;
    }
    if (anchor || dragging || selecting) {queued=next;return;}
    const prior = panel;
    model=next;
    panel=next.panel;
    if (prior.source!==panel.source) {
      search.value="";
      scroll[0]=0;
      if (!page) main.scrollTop=0;
    }
    refresh.disabled=!!panel.updating;
    const notice = $("#notice");
    notice.hidden=!panel.notice;
    notice.textContent=notice.title=panel.notice || "";
    for (const node of [primary,$("#quit"),$("#stamp")]) node.hidden=!notice.hidden;
    const nextSignature = JSON.stringify([panel,model.widget]);
    if (signature!==nextSignature) render();
    signature=nextSignature;
  }
  window.tideReceive = data => {
    if (data?.panel) update(data);
  };
  if (!window.tideSend) bridge?.addEventListener("message",e=>window.tideReceive(e.data));
  gear.append(icon("gear"));
  gear.onclick=()=>navigate(1);
  back.append(icon("back"));
  back.onclick=()=>navigate(0);
  refresh.append(icon("refresh"));
  refresh.onclick=()=>{
    send("refresh");
    if (page) send("inspect-settings");
  };
  $("#quit").prepend(icon("power"));
  $("#quit").onclick=()=>send("quit");
  search.oninput=()=>render(0);
  send("ready");
})();
