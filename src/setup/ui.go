package setup

import (
	"fmt"
	"html"
	"net/http"
	"strings"

	"app/locales"
)

const adminThemeCSS = `
@import url('https://fonts.googleapis.com/css2?family=Outfit:wght@300;400;500;600;700&family=Space+Grotesk:wght@400;500;700&display=swap');
:root{
  /* Primitive tokens: values extracted from the current KitsuSync identity. */
  --bg:#070707;
  --bg2:#0d0d0f;
  --panel:rgba(20,21,24,.76);
  --panel-strong:rgba(14,15,18,.92);
  --panel-soft:rgba(255,255,255,.05);
  --line:rgba(255,255,255,.11);
  --line-strong:rgba(255,255,255,.2);
  --text:#f7f7f4;
  --muted:#b8b5ae;
  --muted-2:#8f8a83;
  --accent:#e85a1a;
  --accent-2:#ff8d48;
  --accent-glow:rgba(232,90,26,.34);
  --danger:#ff6a50;
  --success:#8ecf8b;
  --shadow:0 24px 80px rgba(0,0,0,.46);
  --radius-xl:24px;
  --radius-lg:17px;
  --radius-md:14px;
  --radius-sm:10px;
  --radius-pill:999px;
  --space-1:4px;
  --space-2:8px;
  --space-3:12px;
  --space-4:16px;
  --space-5:24px;
  --space-6:32px;
  --space-major:48px;
  --focus:#6dc3ff;
  --warning:#ffd978;
  --info:#6dc3ff;
  /* Semantic tokens. */
  --color-canvas:var(--bg);
  --color-content:var(--text);
  --color-content-muted:var(--muted);
  --color-content-subtle:var(--muted-2);
  --color-action:var(--accent);
  --color-action-emphasis:var(--accent-2);
  --color-status-success:var(--success);
  --color-status-warning:var(--warning);
  --color-status-danger:var(--danger);
  --color-status-info:var(--info);
  --surface-page:var(--panel);
  --surface-control:rgba(255,255,255,.03);
  --surface-subtle:rgba(255,255,255,.025);
  --surface-overlay:var(--panel-strong);
  --border-default:var(--line);
  --border-emphasis:var(--line-strong);
  --border-focus:var(--focus);
  --border-danger:rgba(255,106,80,.3);
  --space-section:var(--space-5);
  --space-action:var(--space-3);
  /* Component tokens. */
  --page-padding-standard:20px;
  --page-padding-dense:16px;
  --control-height-standard:44px;
  --control-height-dense:38px;
  --control-radius:var(--radius-md);
  --status-radius:var(--radius-pill);
}
*{box-sizing:border-box}
html{scrollbar-gutter:stable;background:#070707}
html,body{min-height:100%;overflow-x:hidden}
/* Per-language stacks for the CJK locales. Specificity beats the per-component
   family rules below. fr/es keep the Latin stack; ja keeps the body stack. No
   font files are bundled: the stacks fall back to the platform's own fonts. */
html[lang="ko"] body,html[lang="ko"] body *{font-family:"Apple SD Gothic Neo","Malgun Gothic","Noto Sans KR",sans-serif}
html[lang="zh-Hans"] body,html[lang="zh-Hans"] body *{font-family:"PingFang SC","Microsoft YaHei","Noto Sans SC",sans-serif}
html[lang="zh-Hant"] body,html[lang="zh-Hant"] body *{font-family:"PingFang TC","Microsoft JhengHei","Noto Sans TC",sans-serif}
/* Language-aware line breaking. Body text wraps (never nowrap); the rules are
   placed before the mobile media rules, which still set white-space:normal on the
   few buttons, tags and badges that must wrap on narrow screens. */
html[lang="ko"] body,html[lang="ko"] body *{word-break:keep-all}
html[lang="ja"] body,html[lang="ja"] body *,html[lang="zh-Hans"] body,html[lang="zh-Hans"] body *,html[lang="zh-Hant"] body,html[lang="zh-Hant"] body *{line-break:strict;word-break:normal}
html[lang="ko"] body,html[lang="ja"] body,html[lang="zh-Hans"] body,html[lang="zh-Hant"] body,html[lang="en"] body,html[lang="fr"] body,html[lang="es"] body{overflow-wrap:break-word}
html[lang="en"] body,html[lang="fr"] body,html[lang="es"] body{hyphens:none}
h1,h2,h3{text-wrap:balance}
.nav-chip,.home-link,.action-link,.btn,.btn-sm,.btn-ghost,.btn-danger,.tag,.lang-select,.metric-label,thead th{white-space:nowrap}
body{
  margin:0;
  color:var(--text);
  font-family:"Outfit","Noto Sans JP",sans-serif;
  font-size:13px;
  background:
    radial-gradient(circle at 20% 12%, rgba(255,119,51,.18), transparent 28%),
    radial-gradient(circle at 78% 18%, rgba(255,95,31,.12), transparent 24%),
    linear-gradient(180deg,#0a0a0b 0%, #090909 38%, #050505 100%);
  letter-spacing:.01em;
}
body::before{
  content:"";position:fixed;inset:0;z-index:0;
  background:
    radial-gradient(circle, rgba(255,190,140,.36) 0 1px, transparent 1.7px) 0 0/32px 32px,
    radial-gradient(circle, rgba(232,90,26,.18) 0 1px, transparent 2px) 12px 18px/68px 68px,
    radial-gradient(ellipse at 20% 30%, rgba(118,54,30,.16), transparent 36%),
    linear-gradient(135deg, rgba(255,255,255,.035), transparent 34%),
    linear-gradient(180deg, transparent, rgba(255,255,255,.02));
  pointer-events:none;opacity:.22;animation:particleDrift 52s linear infinite;
}
body.admin-surface::before{opacity:.145;animation:particleDrift 60s linear infinite}
body::after{content:"";position:fixed;inset:0;z-index:0;background:radial-gradient(circle at 50% 20%, rgba(232,90,26,.14), transparent 32%);pointer-events:none;opacity:.55}
@keyframes particleDrift{from{background-position:0 0,12px 18px,0 0,0 0,0 0}to{background-position:32px 64px,-24px 34px,18px -12px,0 0,0 0}}
body.login-surface{background:#070707}
body.admin-surface{background:var(--bg)}
body.login-surface::before,body.admin-surface::before,body.login-surface::after,body.admin-surface::after{display:none}
.background-canvas{position:fixed;inset:0;z-index:0;width:100%;height:100%;display:block;pointer-events:none;contain:strict}
body.login-surface main{position:fixed;inset:0;z-index:1;display:grid;place-items:center;padding:20px 14px;pointer-events:none}
body.login-surface main>.login-page{width:100%;min-height:0;pointer-events:auto}
@keyframes riseIn{
  from{opacity:0;transform:translateY(10px)}
  to{opacity:1;transform:translateY(0)}
}
@media (prefers-reduced-motion: reduce){
  body::before{animation:none}
  .tile,.section-card,.page-card{animation:none}
  .nav-chip,.home-link,.action-link,.tile{transition:none}
  .nav-chip:hover,.home-link:hover,.action-link:hover,.tile:hover{transform:none}
}
a{text-decoration:none;color:inherit}
button,input,select{font:inherit}
.shell{
  position:relative;
  z-index:1;
  max-width:1100px;
  margin:0 auto;
  padding:20px 14px 48px;
}
.topbar{
  display:flex;
  justify-content:space-between;
  gap:12px;
  align-items:center;
  margin-bottom:18px;
}
.skip-link{position:absolute;left:10px;top:-60px;padding:10px 14px;background:#fff;color:#111;border-radius:8px;z-index:20}
.skip-link:focus{top:10px}
.section-nav{display:flex;gap:8px;flex-wrap:wrap;margin:0 0 18px;padding:8px;border:1px solid var(--line);border-radius:14px;background:rgba(255,255,255,.03)}
.section-link{padding:8px 10px;border:1px solid transparent;border-radius:8px;color:var(--muted);font-weight:600;line-height:1.25;white-space:nowrap}
.section-link.active{color:var(--text);background:rgba(232,90,26,.2);border-color:rgba(232,90,26,.62);box-shadow:inset 0 -2px 0 var(--accent)}
.section-link:hover,.section-link:focus-visible{color:var(--text);background:rgba(232,90,26,.16)}
.production-list-item{display:grid;grid-template-columns:minmax(0,1fr) auto auto;gap:16px;align-items:center}
.production-list-state{display:flex;align-items:center;justify-content:flex-start;min-width:0}
.production-identity{display:flex;align-items:center;justify-content:space-between;gap:16px;margin-bottom:14px}.production-identity h1{margin:0;font-size:clamp(24px,3vw,30px)}
.editorial-workbench:has(>.production-context){max-width:1152px;padding-inline:24px}
.production-tabs{display:flex;flex-wrap:nowrap;gap:4px;overflow-x:auto;overscroll-behavior-inline:contain;border:0;border-bottom:1px solid var(--line);border-radius:0;background:transparent;padding:0 0 6px}.production-tabs .section-link{flex:0 0 auto;white-space:nowrap;padding:8px 12px}
.production-context .production-tabs{gap:22px;margin-bottom:16px}
.production-context .production-tabs .section-link{flex:0 0 auto;padding:8px 2px;border:0;border-radius:0;background:transparent;color:var(--muted);box-shadow:none}
.production-context .production-tabs .section-link.active{position:relative;color:var(--accent-2);background:transparent;border-color:transparent;box-shadow:none}
.production-context .production-tabs .section-link.active::after{content:"";position:absolute;inset-inline:0;bottom:-7px;height:2px;background:var(--accent-2)}
.production-context .production-tabs .section-link:hover,.production-context .production-tabs .section-link:focus-visible{background:transparent;color:var(--text)}
@media (max-width:360px){.production-context .production-tabs{gap:10px}.production-context .production-tabs .section-link{padding-inline:6px}.production-context .production-tabs::after{content:"";flex:0 0 22px;align-self:stretch;position:sticky;right:0;background:linear-gradient(to right,transparent,var(--surface-subtle) 78%);pointer-events:none}}
.production-overview,.production-settings-list{display:grid;gap:0}.production-settings-section{min-width:0;padding:20px 0;border-top:1px solid var(--line)}.production-settings-section:first-child{padding-top:0;border-top:0}.production-settings-section h2{margin:0 0 12px;font-size:1.05rem}.production-overview-status .status-list{gap:0}.production-overview-status .status-row{grid-template-columns:minmax(9rem,1fr) minmax(8rem,auto) minmax(0,1.8fr) auto;gap:10px;padding:10px 0}.production-overview-status .status-row-explanation{font-size:.86rem}.production-current-issues .production-issue-state{margin:0}.production-current-issues .production-issue-empty,.production-activity-empty{margin:0;min-height:36px;display:flex;align-items:center}.production-issue-list{display:grid;gap:8px;margin:0 0 10px;padding-inline-start:1.25rem;color:var(--muted)}
.production-team-page{display:grid;gap:14px;min-width:0}.production-team-page>h2{margin:0;font-size:1.2rem}.production-team-page>.field-help{margin:0}.production-team-table-wrap{overflow:visible;border:0;border-radius:0;background:transparent}.production-team-table{width:100%;table-layout:fixed;}.production-team-col-member{width:22%}.production-team-col-role{width:14%}.production-team-col-position{width:20%}.production-team-col-discord{width:18%}.production-team-col-status{width:26%}.production-team-table thead th{padding:0 10px 10px;border-bottom:1px solid var(--divider-color);font-family:inherit;font-size:.74rem;letter-spacing:.02em;text-transform:none}.production-team-row>th,.production-team-row>td{padding:14px 10px;border:0;border-top:1px solid var(--divider-color);text-align:left;vertical-align:top;align-content:start;overflow-wrap:anywhere;word-break:normal}.production-team-row:first-child>th,.production-team-row:first-child>td{border-top:0}.production-team-row .production-team-member{color:var(--text);font-family:inherit;font-size:inherit;font-weight:600;letter-spacing:normal;text-transform:none}.production-team-cell{min-width:0;overflow-wrap:anywhere}.production-team-cell small{display:block;margin-top:4px;color:var(--muted-2)}.production-team-label{font-size:.74rem;letter-spacing:.02em}.production-team-discord-name{overflow-wrap:anywhere}.production-team-status-inline{display:flex;align-items:center;gap:6px 8px;flex-wrap:wrap}.production-team-status-inline>*{flex:0 0 auto;white-space:nowrap}.production-team-status-actions{display:flex;flex-direction:row;align-items:center;flex-wrap:wrap;gap:6px;min-width:0}.production-team-status-actions>*{max-width:100%;white-space:normal}.production-team-user-link{color:var(--muted);font-size:.82rem;text-decoration:underline;text-underline-offset:2px}.production-settings-disclosure>summary{cursor:pointer;list-style:disclosure-closed;min-height:44px;display:flex;align-items:center;padding-inline-start:1em;color:var(--muted);font-weight:650}.production-settings-disclosure[open]>summary{margin-bottom:12px}
.production-settings-disclosure{display:block}.production-settings-disclosure>.detail-list,.production-settings-disclosure>.production-diagnostics-content{margin-inline-start:2em}.production-technical-details{grid-template-columns:minmax(130px,auto) minmax(0,1fr)}.production-technical-details code{overflow-wrap:anywhere}.production-technical-id{display:flex;align-items:center;gap:8px;min-width:0}.production-technical-id code{flex:1;min-width:0}.production-copy-id{flex:0 0 auto;white-space:nowrap}
.production-diagnostics-content{display:grid;gap:10px;min-width:0}.production-diagnostic-current{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:8px 0;border-bottom:1px solid var(--line)}.production-diagnostics-list{display:grid;gap:0}.production-diagnostic-item{display:grid;grid-template-columns:minmax(10rem,1fr) auto minmax(0,1.5fr);align-items:center;gap:8px 14px;padding:9px 0;border-bottom:1px solid rgba(255,255,255,.06)}.production-diagnostic-item:last-child{border-bottom:0}.production-diagnostic-item small{color:var(--muted);line-height:1.4}
.production-routing-summary-head,.production-routing-summary-row{display:grid;grid-template-columns:minmax(0,1fr) 24px minmax(0,1fr);align-items:center;gap:10px;min-width:0}.production-routing-summary-head{padding:8px 0;color:var(--muted-2);font-size:.8rem}.production-routing-summary-head strong:last-child{grid-column:3}.production-routing-summary-row{padding:10px 0;border-top:1px solid rgba(255,255,255,.07)}.production-routing-summary-row>*{min-width:0;overflow-wrap:anywhere}.production-routing-summary-row>span[aria-hidden]{text-align:center;color:var(--accent-2)}.production-routing-summary .page-heading{flex-wrap:wrap}
.production-notification-table{overflow-x:auto}.production-notification-table table{width:100%;min-width:760px;table-layout:fixed}.production-notification-col-task{width:26%}.production-notification-col-channel{width:24%}.production-notification-col-wfa{width:50%}.production-notification-table th,.production-notification-table td{padding:14px 12px;vertical-align:top}.production-wfa-summary{min-width:0}.production-wfa-summary-line{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);align-items:center;gap:10px;min-width:0}.production-wfa-group{display:flex;align-items:center;gap:7px;min-width:0}.production-wfa-kind{display:inline-flex;align-items:center;min-height:22px;width:max-content;max-width:100%;flex:0 0 auto;padding:2px 7px;border:1px solid var(--line);border-radius:999px;color:var(--muted-2);font-size:.72rem;font-weight:650;line-height:1.2}.production-wfa-value{display:block;min-width:0;padding:0;color:var(--text);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.production-context .production-tabs{overflow-y:hidden}.production-context #panel-notifications{grid-template-columns:minmax(0,1fr)}.production-context #panel-notifications>.production-notifications{min-width:0}.production-notifications>h2{margin:0 0 4px;font-size:1.1rem}.production-routing-summary{padding-block-start:12px}.production-routing-summary .field-help{margin-block-end:0}
.activity-context{min-width:0;color:var(--muted);overflow-wrap:anywhere}.production-wfa-recipients h3{margin:0 0 10px;font-size:1rem}
@media(max-width:760px){.editorial-workbench:has(>.production-context){max-width:100%;padding-inline:14px}.production-identity{align-items:flex-start}.production-overview-status .status-row{grid-template-columns:minmax(0,1fr) auto;gap:6px 12px}.production-overview-status .status-row-explanation{grid-column:1/-1}.production-diagnostic-item{grid-template-columns:minmax(0,1fr) auto}.production-diagnostic-item small{grid-column:1/-1}.production-routing-summary-head,.production-routing-summary-row{grid-template-columns:minmax(0,1fr) 18px minmax(0,1fr);gap:6px}.production-routing-summary .page-heading .status-pill{margin-inline-start:auto}.production-wfa-summary-line{gap:6px}.production-wfa-group{gap:5px}.production-wfa-kind{padding-inline:5px;font-size:.68rem}.production-wfa-edit-groups{grid-template-columns:minmax(0,1fr);gap:12px}.production-routing-editor-footer{justify-content:flex-end;flex-wrap:wrap;gap:10px;margin-top:8px;padding-top:14px;border-top:1px solid var(--line)}.production-routing-editor-footer .btn,.production-routing-editor-footer .btn-ghost{width:auto}.production-team-table-wrap{overflow:visible}.production-team-table,.production-team-table tbody{display:block;width:100%;min-width:0}.production-team-table thead{position:absolute;width:1px;height:1px;margin:-1px;padding:0;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}.production-team-row{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px 14px;padding:14px 0;border-top:1px solid var(--divider-color)}.production-team-row:first-child{border-top:0;padding-top:0}.production-team-row>th,.production-team-row>td{display:grid;grid-template-columns:minmax(0,1fr);gap:4px;min-width:0;padding:0;border:0;overflow-wrap:anywhere}.production-team-row>.production-team-member{grid-column:1/-1}.production-team-row>[data-label]::before{content:attr(data-label);color:var(--muted-2);font-size:.74rem;letter-spacing:.02em}.production-team-status-inline{display:flex;align-items:center;gap:6px 8px;flex-wrap:wrap}.production-team-status-inline>*{flex:0 0 auto;white-space:nowrap}.production-team-status-actions{align-items:flex-start}}
.mapping-list,.status-list{display:grid;gap:10px;margin:0;padding:0;list-style:none}
.status-list{gap:8px}
.delete-result-summary{gap:0;padding:4px 0}.delete-result-summary>div{display:grid;grid-template-columns:minmax(160px,220px) minmax(0,1fr);align-items:start;gap:16px;padding:10px 0;border-bottom:1px solid var(--line)}.delete-result-summary>div:last-child{border-bottom:0}.delete-result-summary dt{color:var(--muted)}.delete-result-summary dd{margin:0;min-width:0;overflow-wrap:anywhere;font-weight:600}
.status-row{display:grid;grid-template-columns:minmax(0,.8fr) auto minmax(0,1.5fr) auto;align-items:center;gap:12px;padding:10px 0;border-bottom:1px solid rgba(255,255,255,.08)}
.status-row:last-child{border-bottom:0}
.status-row-label{font-weight:650;color:var(--text)}
.status-row-value{display:flex;align-items:center;gap:10px;min-width:0;margin:0}
.status-row-explanation{color:var(--muted);line-height:1.45;min-width:0;overflow-wrap:anywhere}
.status-row-action{justify-self:end}
.status-row-action .btn,.status-row-action .btn-ghost{white-space:nowrap}
.pipeline-health-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;margin-top:14px}.system-observability-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}.system-observability-grid article{min-width:0;padding:12px;border:1px solid rgba(255,255,255,.08);border-radius:12px;background:rgba(255,255,255,.025)}.system-observability-grid h3{margin:0 0 5px;font-size:15px}.system-observability-grid p{margin:0;color:var(--muted);font-size:.86rem}.pipeline-health-item{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:8px 14px;padding:14px;border:1px solid rgba(255,255,255,.08);border-radius:14px;background:rgba(255,255,255,.025);min-width:0}.pipeline-health-heading{display:flex;align-items:center;justify-content:space-between;gap:10px;grid-column:1 / -1}.pipeline-health-heading h3{margin:0;font-size:15px}.pipeline-health-item .field-help{margin:0;min-width:0}.pipeline-health-action{justify-self:end;align-self:end;white-space:nowrap}
.status-badge{display:inline-flex;align-items:center;gap:5px;white-space:nowrap;border-radius:999px;padding:5px 9px;border:1px solid rgba(255,255,255,.16);font-size:.78rem;font-weight:700;line-height:1.25}
.status-badge-success{color:#d7f4d4;background:rgba(142,207,139,.12);border-color:rgba(142,207,139,.42)}
.status-badge-warning{color:#fff1c4;background:rgba(255,200,80,.14);border-color:rgba(255,200,80,.44)}
.status-badge-danger{color:#ffd3ca;background:rgba(255,106,80,.13);border-color:rgba(255,106,80,.44)}
.status-badge-blocked{color:#ffe0b3;background:rgba(255,141,72,.14);border-color:rgba(255,141,72,.45)}
.status-badge-neutral{color:var(--muted);background:rgba(255,255,255,.06);border-color:rgba(255,255,255,.18)}
.connection-service-status{display:inline-flex;align-items:center;gap:8px;flex-wrap:wrap}.connection-service-name{font-weight:650;color:var(--text);min-width:5.5rem}
.mapping-list li{display:flex;justify-content:space-between;align-items:flex-start;gap:12px;padding:10px;border-bottom:1px solid var(--line);flex-wrap:wrap}.mapping-list li>*{min-width:0;overflow-wrap:anywhere}.mapping-list li>span{color:var(--muted);text-align:right}
.production-users-panel{display:grid;gap:16px}.production-users-heading{display:flex;align-items:flex-start;justify-content:space-between;gap:16px}.production-users-heading h2{margin:0 0 5px}.production-users-toolbar{display:grid;grid-template-columns:minmax(220px,1fr) minmax(150px,.35fr) auto;align-items:end;gap:10px;padding:12px;border:1px solid rgba(255,255,255,.08);border-radius:12px;background:rgba(255,255,255,.025)}.production-users-toolbar label{display:grid;gap:5px;color:var(--muted-2);font-size:.78rem}.production-users-toolbar input,.production-users-toolbar select{width:100%;min-width:0}.production-users-table-wrap{overflow-x:auto}.production-users-table{min-width:680px;table-layout:fixed}.production-users-table th,.production-users-table td{padding:11px 12px;vertical-align:top;text-align:left}.production-users-table th:nth-child(1){width:23%}.production-users-table th:nth-child(2){width:20%}.production-users-table th:nth-child(3){width:16%}.production-users-table th:nth-child(4){width:23%}.production-users-table th:nth-child(5){width:18%}.production-users-table td strong,.production-users-table td .field-help{display:block;overflow-wrap:anywhere}.production-user-details summary{cursor:pointer;color:var(--accent-2);font-weight:650}.handoff-route-details summary{cursor:pointer;color:var(--text);font-weight:650}.handoff-route-details summary.is-unwired{color:var(--muted);font-weight:400}.handoff-route-details[open] summary{color:var(--accent-2)}.handoff-route-options{display:grid;gap:2px;margin-top:8px}.handoff-route-options .checkbox-label{display:flex;align-items:center;gap:6px;cursor:pointer;min-height:32px}.handoff-route-options .checkbox-label input[type="checkbox"]{width:17px;height:17px;flex:0 0 auto}.handoff-route-none{margin-top:6px;padding-top:6px;border-top:1px solid var(--line)}.handoff-mode-summary{color:var(--muted)}.exception-classify-form{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.exception-classify-form select{width:auto}.production-user-detail-body{display:grid;gap:12px;min-width:280px;margin-top:10px;padding:12px;border:1px solid rgba(255,255,255,.1);border-radius:12px;background:rgba(255,255,255,.025)}.production-user-role-editor{display:grid;gap:8px;padding-top:10px;border-top:1px solid var(--line)}.production-user-role-editor h4{margin:0;font-size:.9rem}.production-user-role-list{display:grid;gap:6px;margin:0;padding:0;list-style:none}.production-user-role-list li{display:flex;justify-content:space-between;gap:10px;align-items:center}.production-user-role-form{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:end;gap:8px}.production-user-role-form label{display:grid;gap:5px;color:var(--muted-2);font-size:.78rem}.production-user-role-form select{width:100%}.production-users-add-panel{display:grid;gap:10px;padding-top:16px;border-top:1px solid var(--line)}.production-participant-details{padding-top:4px;border-top:1px solid var(--line)}.production-participant-details summary{cursor:pointer;color:var(--muted);font-weight:650;padding:8px 0}
.empty-state{display:grid;gap:6px;padding:18px;border:1px dashed rgba(255,255,255,.18);border-radius:14px;background:rgba(255,255,255,.025)}.empty-state-mark{color:var(--accent-2);font-size:1.2rem}.activity-list{display:grid;gap:0;margin:0;padding:0;list-style:none}.activity-row{display:grid;grid-template-columns:minmax(9rem,auto) minmax(0,1fr) minmax(0,1fr) 8.5rem;gap:12px;align-items:center;padding:12px 0;border-bottom:1px solid var(--line)}.activity-row:last-child{border-bottom:0}.activity-date{color:var(--muted);font-variant-numeric:tabular-nums}.activity-result{justify-self:end}.danger-action-block{padding:14px;border:1px solid rgba(255,106,80,.25);border-radius:14px;background:rgba(255,106,80,.035)}.danger-action-block h3{margin-top:0}
.form-stack{display:grid;gap:10px}.notification-language-card h2{margin-bottom:8px}.notification-language-form .lang-select{width:auto}.form-stack label{justify-self:start}.form-stack input,.form-stack select{width:100%;min-width:0}.form-action-row{display:flex;align-items:center;gap:10px}.form-action-row select{flex:1;min-width:0}.user-link-actions{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.user-link-actions form{margin:0}.user-link-actions .user-linking-bulk{display:grid;grid-template-columns:minmax(14rem,1fr) auto;align-items:center;gap:8px;flex:1;min-width:0}.user-link-actions .user-linking-bulk select{min-width:0;width:100%}.settings-block{display:grid;gap:8px;padding:12px 0;border-bottom:1px solid var(--line)}.settings-block:last-of-type{border-bottom:0}
.table-wrap:has(.user-link-grid-row) table{display:grid;grid-template-columns:minmax(0,.8fr) minmax(0,1fr) minmax(0,1.7fr) max-content;width:100%}.table-wrap:has(.user-link-grid-row) thead,.table-wrap:has(.user-link-grid-row) tbody{display:contents}.table-wrap:has(.user-link-grid-row) thead tr,.table-wrap:has(.user-link-grid-row) .user-link-grid-row{display:grid;grid-template-columns:subgrid;grid-column:1 / -1;align-items:stretch;column-gap:12px;min-height:58px}.table-wrap:has(.user-link-grid-row) th,.table-wrap:has(.user-link-grid-row) td{display:flex;align-items:center;min-width:0}.table-wrap:has(.user-link-grid-row) td{min-height:64px}.user-link-discord-identity{display:block;min-width:0;max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.user-link-status-inline{display:flex;align-items:center;gap:6px 8px;flex-wrap:wrap;min-width:0}.user-link-status-inline>*{flex:0 0 auto;white-space:nowrap}.table-wrap:has(.user-link-grid-row) .user-link-actions{width:100%;display:flex;align-items:center;gap:8px;flex-wrap:nowrap;min-width:0}.table-wrap:has(.user-link-grid-row) .user-link-actions select{flex:1 1 0;width:100%;min-width:0;max-width:100%;overflow:hidden;text-overflow:ellipsis}.table-wrap:has(.user-link-grid-row) .user-link-actions .user-linking-bulk{grid-template-columns:minmax(180px,1fr) auto}.table-wrap:has(.user-link-grid-row) .user-link-actions button{white-space:nowrap;min-width:5.5rem}
.detail-list{display:grid;grid-template-columns:minmax(130px,auto) minmax(0,1fr);gap:8px 16px}
.detail-list dd{margin:0;overflow-wrap:anywhere}
.danger-zone{border-color:rgba(255,106,80,.4);margin-top:18px}
.danger-actions{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px;padding-top:14px}
.production-users-simple-section{display:grid;gap:10px;padding-top:16px;border-top:1px solid var(--line)}.production-users-simple-section h3,.production-users-simple-section h4{margin:0}.production-users-simple-list{display:grid;gap:8px;margin:0;padding:0;list-style:none}.production-user-simple-row{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:12px;padding:10px 12px;border:1px solid rgba(255,255,255,.08);border-radius:10px;background:rgba(255,255,255,.025)}.production-user-identity{display:grid;gap:3px;min-width:0}.production-user-simple-row small{color:var(--muted-2);overflow-wrap:anywhere}.production-user-role{font-weight:600}.production-user-supervision{line-height:1.4}.production-user-inline-form{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:end;gap:10px}.production-user-inline-form label{display:grid;gap:5px;color:var(--muted-2);font-size:.82rem}.production-user-role-form-simple{grid-template-columns:minmax(0,1fr) minmax(0,1fr) auto}.production-users-simple-section h4{font-size:.9rem;color:var(--muted-2);padding-top:8px}
.production-routing-add-trigger{margin:10px 0}.production-context [data-routing-editor] tbody tr:last-child{display:none}
.production-routing-editor{display:grid;grid-template-columns:minmax(0,1fr);min-width:0;gap:16px}.production-routing-editor .page-heading{margin:0}.production-routing-editor table{table-layout:fixed}.production-routing-editor th,.production-routing-editor td{vertical-align:middle}.production-routing-editor th:first-child,.production-routing-editor td:first-child{width:42%}.production-routing-editor th:nth-child(2),.production-routing-editor td:nth-child(2){width:48%;display:table-cell!important}.production-routing-editor th:last-child,.production-routing-editor td:last-child{width:10%;text-align:right}.production-routing-editor td select{width:calc(100% - 24px);min-width:0}.production-routing-editor .routing-destination-select{margin:0;border-color:transparent;background:transparent;padding-left:0;box-shadow:none}.production-routing-editor .routing-destination-select:focus{border-color:var(--accent-2);background:var(--surface)}.production-routing-editor td>span[aria-hidden]{display:inline-block;width:18px;text-align:center;color:var(--accent-2)}.production-routing-editor .routing-task-type-name{display:inline-block;font-weight:600;padding-left:6px}.production-routing-editor .routing-drag-handle{cursor:grab}.production-routing-editor tr.is-dragging{opacity:.45;background:rgba(255,141,72,.12)}.production-routing-editor tr.drag-over{box-shadow:inset 0 -3px 0 var(--accent-2)}.production-routing-editor-actions{align-items:center;gap:12px;margin-top:var(--space-action-section,24px)}.routing-destructive-note{margin:0}.production-routing-summary .page-heading{align-items:center}.production-routing-summary .status-pill{white-space:nowrap}.routing-row-menu{position:relative;display:inline-block}.routing-row-menu summary{display:grid;place-items:center;width:32px;height:32px;border:1px solid var(--border);border-radius:8px;cursor:pointer;list-style:none;font-size:1.2rem;line-height:1;color:var(--muted)}.routing-row-menu summary::-webkit-details-marker{display:none}.routing-row-menu summary:hover,.routing-row-menu[open] summary{border-color:var(--accent-2);color:var(--text)}.routing-row-menu-panel{position:absolute;z-index:3;right:0;top:calc(100% + 6px);display:grid;min-width:190px;padding:6px;border:1px solid var(--border);border-radius:10px;background:var(--surface);box-shadow:0 12px 28px rgba(0,0,0,.28);text-align:left}.routing-row-menu-panel button{width:100%;padding:8px 10px;border:0;background:transparent;color:var(--text);text-align:left;cursor:pointer}.routing-row-menu-panel button:hover{background:rgba(255,255,255,.07)}.routing-row-menu-panel .routing-menu-delete{margin-top:5px;padding-top:10px;border-top:1px solid var(--border);color:#ff9577}.routing-delete-dialog{max-width:420px;border:1px solid rgba(255,106,80,.5);border-radius:14px;padding:20px;background:var(--surface);color:var(--text)}.routing-delete-dialog::backdrop{background:rgba(0,0,0,.62)}.routing-delete-dialog form{display:grid;gap:14px}.routing-delete-dialog label{display:grid;gap:6px}.routing-delete-dialog small{color:var(--muted-2)}.routing-delete-dialog .button-row{justify-content:flex-end}
.production-routing-editor tbody>[data-routing-row].selected>td{background:rgba(255,141,72,.055);border-bottom-color:rgba(255,141,72,.22)}.production-routing-editor tbody>[data-routing-row].selected>td:first-child{box-shadow:inset 3px 0 0 var(--accent-2)}.production-routing-editor tbody>[data-route-editor][hidden],.production-routing-editor tbody>[data-routing-new-editor][hidden]{display:none}.production-routing-editor tbody>.routing-inline-editor-row>td{padding:0 0 14px!important;border:0}.production-routing-editor tbody>.routing-inline-editor-row .production-wfa-edit-panel{margin:0 8px 2px;padding:16px 18px;gap:16px;border-color:var(--border);border-radius:10px;background:rgba(255,255,255,.025)}.production-routing-editor .routing-pending-removal{display:block;margin-top:4px;color:var(--color-warning,#f0c36a);font-size:.74rem;white-space:nowrap}.production-routing-editor .routing-inline-undo{min-height:28px;padding:3px 7px;font-size:.76rem}.production-routing-editor-footer{align-items:center;min-height:42px}.production-routing-editor-footer [data-pending-status]{margin-inline-end:auto;color:var(--muted-2);font-size:.82rem}.production-wfa-edit-panel .production-wfa-channel{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:12px 18px;align-items:end}.production-wfa-edit-panel .production-wfa-channel>label{display:grid;gap:6px;min-width:0}.production-wfa-edit-panel .production-wfa-channel>[data-new-channel-help]{grid-column:1/-1}.production-wfa-edit-panel .production-wfa-recipient-block{display:grid;gap:0;min-width:0}.production-wfa-edit-panel .production-wfa-recipient-block h5{margin:0;padding-bottom:8px;border-bottom:1px solid var(--line);font-size:.86rem}.production-wfa-recipient-row{display:grid;grid-template-columns:100px minmax(0,1fr) auto;align-items:center;gap:10px;min-width:0;padding:10px 0;border-bottom:1px solid var(--line)}.production-wfa-recipient-row:last-child{border-bottom:0}.production-wfa-recipient-kind{color:var(--muted-2);font-size:.8rem}.production-wfa-recipient-row .field-help{grid-column:2/-1;margin:0;font-size:.75rem}.production-wfa-recipient-row [data-wfa-target-list]{display:grid;gap:5px;margin:0;padding:0;list-style:none;min-width:0}.production-wfa-recipient-row [data-wfa-target-list] li{display:flex;align-items:center;justify-content:space-between;gap:8px;min-width:0;overflow-wrap:anywhere}.production-wfa-recipient-row [data-wfa-add-target]{justify-self:end;width:auto;min-height:32px;padding:4px 9px;font-size:.8rem}.recipient-mode-tabs{display:flex;gap:6px;margin:12px 0;border-bottom:1px solid var(--line)}.recipient-mode-tabs [role=tab]{padding:8px 12px;border:0;border-bottom:2px solid transparent;border-radius:0;background:transparent;color:var(--muted-2)}.recipient-mode-tabs [role=tab][aria-selected=true]{border-bottom-color:var(--accent-2);color:var(--text)}.recipient-empty-state{margin:8px 0;padding:12px;border:1px solid var(--border);border-radius:8px;background:rgba(255,255,255,.025)}
.production-users-panel{gap:var(--space-action-section,24px)}.production-user-role-form-simple{align-items:end}.production-user-role-form-simple .btn{align-self:end;min-height:44px;margin-bottom:var(--space-2,8px)}
.production-reviewer-manager{min-width:0}.reviewer-task-type-select,.reviewer-target-form{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:end;gap:10px}.reviewer-task-type-select label,.reviewer-target-form label{display:grid;gap:6px;min-width:0;color:var(--muted-2);font-size:.82rem}.reviewer-task-type-select select,.reviewer-target-form select{width:100%;min-width:0}.reviewer-group{display:grid;gap:6px;min-width:0}.reviewer-group h4{padding-top:2px}.reviewer-target-list .reviewer-target-row{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center}.reviewer-target-row>span:first-child{display:grid;gap:3px;min-width:0;overflow-wrap:anywhere}.reviewer-target-row small{color:var(--muted-2)}.reviewer-target-add{display:grid;gap:12px}.reviewer-target-reset{display:flex;justify-content:flex-end}
.production-wfa-edit-panel{display:grid;gap:14px;min-width:0;padding:16px;border:1px solid var(--line);border-radius:12px;background:rgba(255,255,255,.025)}.production-wfa-edit-heading{display:grid;gap:4px;padding-bottom:10px;border-bottom:1px solid var(--line)}.production-wfa-edit-heading>span{color:var(--muted-2);font-size:.74rem}.production-wfa-edit-panel h4,.production-wfa-edit-panel p{margin:0}.production-wfa-channel{display:grid;gap:6px;min-width:0;color:var(--muted-2);font-size:.82rem}.production-wfa-channel [data-wfa-channel-control],.production-wfa-channel select{width:100%;min-width:0}.production-wfa-channel .routing-destination-select{border-color:var(--border);background:var(--surface);padding-inline:10px;box-shadow:none}.production-wfa-edit-groups{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:18px;min-width:0}.production-wfa-edit-panel [data-wfa-automatic],.production-wfa-edit-panel [data-wfa-additional]{display:grid;align-content:start;gap:7px;min-width:0}.production-wfa-edit-panel [data-wfa-automatic]>*,.production-wfa-edit-panel [data-wfa-target-list]{overflow-wrap:anywhere}.production-wfa-edit-panel [data-wfa-automatic-value]{color:var(--text)}.production-wfa-edit-panel [data-wfa-target-list]{display:grid;gap:6px;margin:0;padding:0;list-style:none}.production-wfa-edit-panel [data-wfa-target-list] li{display:flex;justify-content:space-between;align-items:center;gap:12px;min-width:0;padding:6px 0;border-bottom:1px solid var(--line)}.production-wfa-edit-panel [data-wfa-target-list] li:last-child{border-bottom:0}.production-wfa-edit-panel .production-wfa-add-target{justify-self:start;width:auto;min-height:34px;padding:5px 10px}.production-routing-editor-footer{justify-content:flex-end;gap:10px;margin-top:8px;padding-top:14px;border-top:1px solid var(--line)}.production-routing-editor-footer .btn,.production-routing-editor-footer .btn-ghost{width:auto}.production-wfa-edit-panel dialog,.production-team-page dialog{width:min(460px,calc(100vw - 24px));max-width:calc(100vw - 24px);max-height:min(80vh,720px);overflow:auto;border:1px solid var(--border);border-radius:12px;padding:20px;background:var(--surface);color:var(--text);box-shadow:0 20px 56px rgba(0,0,0,.55)}.production-wfa-edit-panel dialog::backdrop,.production-team-page dialog::backdrop{background:rgba(0,0,0,.62)}.production-wfa-edit-panel dialog label,.production-team-page dialog label{display:grid;gap:6px;margin:12px 0;color:var(--muted-2)}.production-wfa-edit-panel dialog select,.production-team-page dialog select{width:100%;min-width:0}.production-wfa-edit-panel dialog .button-row,.production-team-page dialog .button-row{justify-content:flex-end;flex-wrap:wrap}
@media(max-width:760px){.production-list-item{grid-template-columns:1fr}.production-list-state{min-width:0}.danger-actions{grid-template-columns:1fr}.section-nav{overflow-x:auto;flex-wrap:nowrap}.section-link{white-space:nowrap}.activity-row{grid-template-columns:1fr;gap:5px}.activity-result{justify-self:start}.mapping-list li>span{text-align:left}.status-row-action .btn,.status-row-action .btn-ghost{white-space:normal}.form-action-row{align-items:stretch;flex-direction:column}.form-action-row .btn{width:100%}}
@media(max-width:760px){.production-users-heading{flex-direction:column}.production-users-heading .btn{width:100%}.production-users-toolbar{grid-template-columns:1fr}.production-user-role-form{grid-template-columns:1fr}.production-user-role-form .btn{width:100%}.production-user-role-form-simple{grid-template-columns:1fr}.production-user-simple-row{grid-template-columns:1fr auto}.production-user-simple-row form{grid-column:2}.production-user-inline-form{grid-template-columns:1fr}.production-user-inline-form .btn{width:100%}}
@media(max-width:760px){.reviewer-task-type-select,.reviewer-target-form{grid-template-columns:1fr}.reviewer-task-type-select .btn,.reviewer-target-form .btn{width:100%}.reviewer-target-list .reviewer-target-row{grid-template-columns:1fr auto;align-items:start}}
@media(max-width:760px){.user-link-actions{align-items:stretch}.table-wrap:has(.user-link-grid-row) .user-link-actions{flex-wrap:wrap}.table-wrap:has(.user-link-grid-row) .user-link-actions select{flex:0 0 auto;width:100%}.user-link-actions .user-linking-bulk{width:100%;grid-template-columns:1fr auto}.user-link-actions .user-linking-bulk select{grid-column:1 / -1}}
@media(max-width:760px){.table-wrap:has(.user-link-grid-row) table{display:block}.table-wrap:has(.user-link-grid-row) thead{display:none}.table-wrap:has(.user-link-grid-row) tbody{display:block}.table-wrap:has(.user-link-grid-row) .user-link-grid-row{display:grid;grid-template-columns:1fr;gap:8px;padding:12px 0;border-bottom:1px solid rgba(255,255,255,.08)}.table-wrap:has(.user-link-grid-row) td{display:grid;grid-template-columns:minmax(8rem,.8fr) minmax(0,1.2fr);gap:8px;min-height:0;padding:4px 0}.table-wrap:has(.user-link-grid-row) td::before{content:attr(data-label);color:var(--muted-2);font-size:12px}.table-wrap:has(.user-link-grid-row) td:nth-child(3){display:block}.table-wrap:has(.user-link-grid-row) td:nth-child(3)::before{display:block;margin-bottom:6px}}
 .brand-block{
  display:flex;
  gap:8px;
  align-items:flex-start;
  color:inherit;
  text-decoration:none;
  min-width:0;
}
.eyebrow{
  color:var(--accent-2);
  text-transform:uppercase;
  letter-spacing:.24em;
  font-size:9px;
  font-family:"Space Grotesk","Outfit",sans-serif;
}
.brand-title{
  font-size:24px;
  font-weight:700;
  line-height:1.02;
  letter-spacing:-.03em;
  margin:6px 0 8px;
}
.brand-sub{
  color:var(--muted);
  max-width:680px;
  line-height:1.65;
  font-size:11px;
}
.brand-sub:empty{display:none}
.top-actions{
  display:flex;
  gap:7px;
  align-items:center;
  flex-wrap:wrap;
  justify-content:flex-end;
  flex:0 1 auto;
  min-width:0;
}
.top-actions nav{
  min-width:0;
}
.glass{
  background:var(--surface-page);
  border:1px solid var(--border-default);
  box-shadow:none;
}
.nav-card{
  padding:0;
  border:0;
  border-radius:0;
  display:flex;
  flex-wrap:wrap;
  gap:4px;
  background:transparent;
  box-shadow:none;
}
.mobile-nav{display:none}
.mobile-nav summary{list-style:none;cursor:pointer;min-height:44px;padding:8px 12px;display:flex;align-items:center;justify-content:space-between;color:var(--muted);font-weight:700}
.mobile-nav summary::-webkit-details-marker{display:none}
.mobile-nav summary::after{content:"＋";color:var(--accent);font-size:18px;line-height:1}
.mobile-nav[open] summary::after{content:"−"}
.mobile-nav .nav-card{margin-top:4px;display:grid;grid-template-columns:1fr;gap:4px;background:rgba(255,255,255,.025);box-shadow:none}
.mobile-nav .nav-chip{width:100%;justify-content:flex-start}
.nav-chip,.home-link,.action-link{
	border-radius:999px;
	min-height:44px;
  padding:8px 12px;
  display:inline-flex;
  align-items:center;
  gap:7px;
  color:var(--muted);
  background:rgba(255,255,255,.03);
  border:1px solid rgba(255,255,255,.05);
  transition:color .18s ease, background-color .18s ease, border-color .18s ease, transform .18s ease;
}
.nav-chip:hover,.home-link:hover,.action-link:hover{
  color:var(--text);
  border-color:rgba(255,255,255,.18);
  transform:translateY(-1px);
}
.nav-chip.active{
  color:var(--text);
  background:linear-gradient(180deg, rgba(255,255,255,.14), rgba(255,255,255,.05));
  box-shadow:inset 0 1px 0 rgba(255,255,255,.12);
}
.lang-select{
  width:auto;
  flex:0 0 auto;
  max-width:min(240px,100%);
  min-height:44px;
  padding:0 32px 0 14px;
  border:1px solid rgba(255,255,255,.05);
  border-radius:var(--control-radius);
  background-color:rgba(255,255,255,.03);
  background-image:url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='8' viewBox='0 0 12 8'%3E%3Cpath d='M1 1.5l5 5 5-5' fill='none' stroke='%23b8b5ae' stroke-width='1.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E");
  background-repeat:no-repeat;
  background-position:right 12px center;
  background-size:12px 8px;
  -webkit-appearance:none;
  -moz-appearance:none;
  appearance:none;
  color:var(--text);
  color-scheme:dark;
  font-size:14px;
  line-height:normal;
  cursor:pointer;
}
.lang-select:focus-visible{outline:2px solid var(--focus);outline-offset:2px}
.lang-select option{background:#191a1e;color:#f7f7f4}
.page-card{border-radius:var(--radius-xl);padding:var(--page-padding-standard);}
.login-page{min-height:calc(100vh - 100px);display:flex;align-items:center;justify-content:center;padding:24px 0}
.login-card{margin:0!important}
.login-card .section-card{background-color:#151619}
.page-heading{display:flex;justify-content:space-between;gap:12px;align-items:flex-start;margin-bottom:12px;}
.page-heading p{margin:8px 0 0;color:var(--muted);line-height:1.6;}
.toast{border-radius:14px;padding:10px 12px;margin-bottom:12px;background:rgba(142,207,139,.1);border:1px solid rgba(142,207,139,.22);color:#d8f0d6;}
.toast.toast-error{background:rgba(255,106,80,.10);border-color:rgba(255,106,80,.30);color:#ffd3ca;}
.dashboard-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:10px;}
.tile{min-height:152px;padding:14px;border-radius:20px;position:relative;overflow:hidden;background:linear-gradient(180deg, rgba(255,255,255,.08), rgba(255,255,255,.03)),linear-gradient(140deg, rgba(232,90,26,.06), transparent 48%);border:1px solid rgba(255,255,255,.1);box-shadow:var(--shadow);transition:transform .18s ease, border-color .18s ease;}
.tile,.section-card,.page-card{animation:none;}
.tile:hover{transform:translateY(-2px);border-color:rgba(255,255,255,.18);}
.tile::after{content:"";position:absolute;inset:auto -20% -36% auto;width:150px;height:150px;border-radius:50%;background:radial-gradient(circle, rgba(232,90,26,.22), transparent 70%);pointer-events:none;}
.tile-icon{width:38px;height:38px;border-radius:14px;display:grid;place-items:center;margin-bottom:10px;color:var(--text);background:linear-gradient(180deg, rgba(255,255,255,.12), rgba(255,255,255,.04));border:1px solid rgba(255,255,255,.12);font-size:17px;}
.tile-title{font-size:16px;font-weight:600;letter-spacing:-.02em}
.tile-sub{margin-top:6px;color:var(--muted);line-height:1.45;font-size:11px}
.section-stack{display:grid;gap:var(--space-section)}
.section-stack>.section-card{min-width:0}
.section-card{border-radius:var(--radius-lg);padding:14px;background:var(--surface-subtle);}
.connections-card{padding:18px;}
 .connections-summary-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px;align-items:stretch}.connections-summary-grid>.connections-card{height:auto;display:flex;flex-direction:column;border-radius:14px;padding:12px;background:rgba(255,255,255,.045);border-color:rgba(255,255,255,.14);box-shadow:inset 0 1px 0 rgba(255,255,255,.045)}.connections-summary-grid>.connections-card>.connection-advanced-details{margin-top:auto}.connections-summary-grid .connection-field-list{flex:1}
 .connections-summary-grid .connection-field-list,.connections-edit-grid .connection-field-list{gap:3px;}
 .connections-summary-grid .connection-field-row{grid-template-columns:minmax(96px,.8fr) minmax(0,1.2fr);min-height:32px;gap:10px;}
.connections-card-header{align-items:center;margin-bottom:14px;}
.connections-section{padding:0 0 14px;margin:0 0 14px;}
.connections-section h2{margin:0 0 8px;}
.connections-section:last-of-type{border-bottom:1px solid var(--line);}
.connection-field-list{display:grid;gap:4px;margin:0;padding:0;}
.connection-field-row{display:grid;grid-template-columns:minmax(180px,240px) minmax(0,1fr);align-items:center;gap:12px;min-height:38px;}
.connection-field-row dt{color:var(--muted);font-size:12px;}
.connection-field-row dd{margin:0;min-width:0;display:flex;align-items:center;min-height:30px;}
.connection-form-field{display:grid;gap:4px;align-content:start;margin:0 0 10px;}
.connection-form-field:last-child{margin-bottom:0;}
.connection-form-field label{margin:0;}
.connection-form-field .field-help{margin:0;}
.connection-state-row{display:grid;grid-template-columns:auto minmax(0,1fr) auto minmax(0,1fr);align-items:center;gap:6px 12px;margin:2px 0 12px;padding:4px 0 10px;border:0;border-bottom:1px solid var(--line);border-radius:0;background:transparent}
.connection-state-label{color:var(--muted);font-size:11px;font-weight:600;letter-spacing:.04em}
.connection-state-value{font-size:12px;font-weight:600;line-height:1.25}.connection-state-value.ok{color:#b8e6b2}.connection-state-value.warn{color:#ffe09a}.connection-state-value.warning{color:#ffe09a}.connection-state-value.bad{color:#ffb8aa}
 .page-card:has(.connections-edit-stack){padding:16px;border-radius:18px;background:var(--panel);box-shadow:var(--shadow),inset 0 1px 0 rgba(255,255,255,.06);}
 .connections-edit-stack{gap:12px;padding:0;border:0;background:transparent;box-shadow:none;}
 .page-card:has(.connections-edit-stack) .connections-card-header{margin-bottom:10px;}
 .connections-edit-summary{display:flex;align-items:center;justify-content:space-between;gap:16px;padding:0 2px;}
 .connections-edit-summary .hint{margin:0;}
 .connections-edit-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px;align-items:stretch;}
 .connections-edit-grid>.connections-card{height:auto;display:flex;flex-direction:column;border-radius:14px;padding:14px;background:rgba(255,255,255,.045);border-color:rgba(255,255,255,.14);box-shadow:inset 0 1px 0 rgba(255,255,255,.045);}
 .connections-edit-grid .connection-save-form{display:flex;flex:1;flex-direction:column;}
 .connections-edit-grid .connection-form-field{gap:3px;margin-bottom:7px;}
  .connections-edit-grid input{min-height:var(--control-height-standard);padding:10px 10px;border-radius:var(--control-radius);}
 .connections-edit-grid .field-help{font-size:11px;line-height:1.45;}
 .connections-edit-grid .connection-state-row{margin:0 0 8px;padding:2px 0 8px;}
 .connections-edit-grid .connections-actions{margin-top:auto;padding-top:12px;}
 .page-card:has(.connections-summary-grid) .connections-card-header{margin-bottom:8px;}
 .page-card:has(.connections-summary-grid) .connection-state-value{font-size:12px;}
 .page-card:has(.connections-summary-grid) .connections-card .connection-field-row{min-height:28px;}
.connections-actions{margin-top:0;padding-top:0;padding-bottom:0;}
.hint,.muted{color:var(--muted);line-height:1.7}
.form-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(210px,1fr));gap:9px;}
.form-span-2{grid-column:span 2}
label{display:block;margin:0 0 8px;color:#ddd8d0;font-size:12px;text-transform:uppercase;letter-spacing:.16em;font-family:"Space Grotesk","Outfit",sans-serif;}
input:not([type="checkbox"]):not([type="radio"]),select,textarea{width:100%;min-width:0;border-radius:var(--control-radius);border:1px solid var(--border-emphasis);background:rgba(8,8,10,.7);color:var(--color-content);padding:10px 12px;outline:none;transition:border-color .18s ease, box-shadow .18s ease, background-color .18s ease;}
input:not([type="checkbox"]):not([type="radio"]),select{min-height:var(--control-height-standard);}
input:focus,select:focus,textarea:focus{border-color:rgba(255,141,72,.72);box-shadow:0 0 0 3px rgba(232,90,26,.16);}
button:focus-visible,a:focus-visible,summary:focus-visible{outline:3px solid var(--border-focus);outline-offset:3px;}
input:not([type="checkbox"]):not([type="radio"]):focus-visible,select:focus-visible,textarea:focus-visible{outline:3px solid var(--border-focus);outline-offset:3px;}
summary:focus-visible{border-radius:10px;}
input[readonly],input[disabled],select[disabled]{opacity:.72;cursor:not-allowed;}
.field-help{color:var(--muted-2);font-size:12px;margin-top:6px;line-height:1.55;}
.button-row{display:flex;gap:6px;align-items:center;flex-wrap:wrap;margin-top:12px;}
.btn,.btn-sm,.btn-ghost,.btn-danger{display:inline-flex;align-items:center;justify-content:center;border:none;border-radius:var(--radius-pill);min-height:var(--control-height-standard);padding:8px 14px;cursor:pointer;font-weight:600;font-family:"Space Grotesk","Outfit",sans-serif;letter-spacing:.04em;transition:transform .18s ease, opacity .18s ease, box-shadow .18s ease, background-color .18s ease, border-color .18s ease;}
.btn:hover,.btn-sm:hover,.btn-ghost:hover,.btn-danger:hover{transform:translateY(-1px)}
.btn:disabled,.btn-sm:disabled,.btn-ghost:disabled,.btn-danger:disabled{cursor:not-allowed;opacity:.72;transform:none}
.btn:disabled,.btn-sm:disabled,.btn-ghost:disabled,.btn-danger:disabled{color:var(--muted);background:rgba(255,255,255,.06);border-color:rgba(255,255,255,.1);box-shadow:none}
.btn{color:#140904;background:linear-gradient(135deg, var(--accent), var(--accent-2));box-shadow:none;}
.btn-sm{color:#140904;background:linear-gradient(135deg, rgba(255,141,72,.94), rgba(232,90,26,.9));padding:6px 10px;}
.btn-ghost{color:var(--text);background:rgba(255,255,255,.06);border:1px solid rgba(255,255,255,.12);}
.btn-danger{color:#fff5f2;background:rgba(255,106,80,.18);border:1px solid rgba(255,106,80,.3);}
.status-pill,.tag{display:inline-flex;align-items:center;gap:4px;padding:5px 8px;border-radius:var(--status-radius);background:var(--surface-control);border:1px solid var(--border-default);color:var(--color-content-muted);font-size:12px;line-height:1.25;}
.status-pill{white-space:nowrap;}
.status-pill.ok{color:#d7f4d4;border-color:rgba(142,207,139,.28);background:rgba(142,207,139,.08)}
.status-pill.warn{color:#fff1c4;border-color:rgba(255,200,80,.3);background:rgba(255,200,80,.1)}
.status-pill.bad{color:#ffd3ca;border-color:var(--border-danger);background:rgba(255,106,80,.08)}
@media (max-width:760px){.status-row{grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:6px 10px}.status-row-label{grid-column:1}.status-row-value{grid-column:2;justify-content:flex-start}.status-row-explanation{grid-column:1 / -1}.status-row-action{grid-column:1 / -1;justify-self:start}.status-badge{white-space:normal}.pipeline-health-grid,.system-observability-grid{grid-template-columns:1fr}.pipeline-health-item{grid-template-columns:1fr}.pipeline-health-action{justify-self:start}}
@media (max-width:760px){.connections-edit-grid .connection-save-form{flex:initial}.connections-edit-grid .connections-actions{margin-top:12px;}}
.connection-field-row{overflow-wrap:anywhere;}
.page-card:has(.connections-edit-stack) .connections-edit-grid .connections-actions{margin-top:auto;padding-top:12px;}
@media (max-width:760px){.page-card:has(.connections-edit-stack) .connections-edit-grid .connections-actions{margin-top:12px;}}
@media (max-width:760px){.connection-field-row{grid-template-columns:1fr;gap:2px;min-height:0;padding:5px 0}.connection-field-row dd{min-height:28px}.connections-card{padding:14px}.connections-section{padding-bottom:12px;margin-bottom:12px}.connection-state-row{grid-template-columns:auto minmax(0,1fr);gap:6px 10px}}
@media (max-width:760px){.connections-edit-stack{padding:14px;border-radius:16px}.connections-edit-summary{align-items:flex-start;flex-direction:column;gap:6px}.connections-edit-grid{grid-template-columns:1fr;}}
@media (max-width:760px){.connections-summary-grid{grid-template-columns:1fr}.connections-summary-grid>.connections-card{height:auto}}
.table-wrap{overflow:auto;border-radius:16px;border:1px solid rgba(255,255,255,.08);background:rgba(4,4,6,.35);}
table{width:100%;border-collapse:collapse}
th,td{padding:9px 10px;border-bottom:1px solid rgba(255,255,255,.07);text-align:left;vertical-align:top;overflow-wrap:anywhere;word-break:break-word}
th{color:var(--muted-2);font-size:12px;text-transform:uppercase;letter-spacing:.16em;font-family:"Space Grotesk","Outfit",sans-serif;font-weight:500;}
th[scope=row]{color:var(--text);text-transform:none;letter-spacing:normal;font-family:inherit;font-size:inherit;}
code{background:rgba(255,255,255,.06);padding:4px 8px;border-radius:10px;color:#fff7f0;}
.empty{text-align:center;padding:18px 12px;border-radius:16px;border:1px dashed rgba(255,255,255,.16);background:rgba(255,255,255,.03);}
.metric-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:9px;}
.dashboard-intro{display:flex;justify-content:space-between;align-items:flex-start;gap:16px;padding:2px 2px 0}.dashboard-summary-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:10px}.dashboard-queue{width:100%}.dashboard-queue .list-tight{display:grid;gap:0;margin:0;padding:0;list-style:none}.dashboard-queue-row{display:grid;grid-template-columns:minmax(0,1fr) auto auto;gap:14px;align-items:center;padding:13px 0;border-bottom:1px solid var(--line)}.dashboard-queue-row:last-child{border-bottom:0}.dashboard-queue-row>div{display:grid;gap:4px;min-width:0}.dashboard-lower-grid{display:grid;grid-template-columns:minmax(0,2fr) minmax(260px,1fr);gap:16px}.dashboard-lower-grid .section-card{min-width:0}.dashboard-side-stack{display:grid;gap:16px;align-content:start;min-width:0}.dashboard-status-list{display:grid;gap:0}.dashboard-status-row{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,auto);align-items:center;gap:10px;padding:9px 0;border-bottom:1px solid var(--line)}.dashboard-status-row:last-child{border-bottom:0}.dashboard-status-label{font-weight:650;overflow-wrap:anywhere}.activity-columns{display:grid;grid-template-columns:minmax(9rem,auto) minmax(0,1fr) minmax(0,1fr) auto;gap:12px;padding:0 0 8px;color:var(--muted-2);font-size:11px}.dashboard-activity-row{grid-template-columns:minmax(9rem,auto) minmax(0,1fr) minmax(0,1fr) auto}.dashboard-intro+.dashboard-summary-grid{margin-top:2px}
.dashboard-cta{display:flex;align-items:center;justify-content:space-between;gap:18px;padding:18px 22px;border:1px solid rgba(232,90,26,.72);border-radius:18px;background:linear-gradient(105deg,rgba(232,90,26,.22),rgba(255,141,72,.08));box-shadow:0 10px 26px rgba(232,90,26,.1)}.dashboard-cta-kicker{color:var(--accent-2);font-size:11px;font-weight:700;letter-spacing:.12em;text-transform:uppercase}.dashboard-cta p{margin:0}.dashboard-cta-action{flex:0 0 auto}.dashboard-menu-wrap{display:grid;gap:22px}.dashboard-menu{display:grid;gap:12px}.dashboard-menu-grid{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));gap:10px}.dashboard-menu-card{display:flex;min-width:0;min-height:178px;flex-direction:column;gap:12px;padding:18px;border:1px solid rgba(255,255,255,.1);border-radius:18px;background:linear-gradient(160deg,rgba(255,255,255,.065),rgba(255,255,255,.025));color:var(--text);text-decoration:none;transition:border-color .18s ease,transform .18s ease,background .18s ease}.dashboard-menu-card:hover,.dashboard-menu-card:focus-visible{border-color:rgba(255,141,72,.62);background:linear-gradient(160deg,rgba(255,141,72,.13),rgba(255,255,255,.035));transform:translateY(-2px)}.dashboard-menu-icon{display:grid;place-items:center;width:42px;height:42px;border-radius:50%;background:rgba(232,90,26,.18);border:1px solid rgba(255,141,72,.3);color:var(--accent-2);font-weight:800}.dashboard-menu-copy{display:grid;gap:7px;min-width:0}.dashboard-menu-copy strong{font-size:17px;overflow-wrap:anywhere}.dashboard-menu-arrow{margin-top:auto;color:var(--accent-2);font-size:20px}.dashboard-quick{display:none}.section-stack>.dashboard-intro{order:1}.section-stack>.dashboard-summary-grid{order:2}.section-stack>.dashboard-queue{order:3}.section-stack>.dashboard-menu-wrap{order:4}.section-stack>.dashboard-lower-grid{order:5}
.metric-card{border-radius:16px;padding:12px;background:rgba(255,255,255,.04);border:1px solid rgba(255,255,255,.08);}.metric-card.semantic-good{border-color:rgba(142,207,139,.28)}.metric-card.semantic-good .metric-value{color:#a6e0a2}.metric-card.semantic-warning{border-color:rgba(255,200,80,.34)}.metric-card.semantic-warning .metric-value{color:#ffd978}.metric-card.semantic-danger{border-color:rgba(255,106,80,.34)}.metric-card.semantic-danger .metric-value{color:#ffb4a7}.metric-card.semantic-neutral .metric-value{color:var(--text)}
.production-count-breakdown,.production-list-summary{display:flex;flex-wrap:wrap;gap:6px 14px;color:var(--muted-2);font-size:12px}.production-count-breakdown strong,.production-list-summary strong{color:var(--text);font-weight:600}.production-list-summary{margin:0;padding:0 2px}
.metric-label{color:var(--muted-2);font-size:12px;text-transform:uppercase;letter-spacing:.14em;}
.metric-value{margin-top:6px;font-size:18px;font-weight:600;letter-spacing:-.03em;}
.metric-value-host{font-size:16px;line-height:1.4;word-break:break-all;}
.metric-value-host code{display:inline-block;font-size:.92em;line-height:1.4;}
.accordion{border-radius:20px;overflow:hidden;border:1px solid rgba(255,255,255,.09);background:rgba(255,255,255,.04);}
.accordion summary{list-style:none;cursor:pointer;display:flex;justify-content:space-between;align-items:flex-start;gap:10px;padding:12px 14px;flex-wrap:wrap;}
.accordion summary::-webkit-details-marker{display:none}
.accordion summary:hover{background:rgba(255,255,255,.04);}
.accordion-body{padding:0 14px 14px;}
.accordion-summary-main{flex:1 1 320px;min-width:0;}
.accordion-summary-main .tile-title{overflow-wrap:anywhere;word-break:break-word}
.accordion-summary-side{display:flex;align-items:center;justify-content:flex-end;gap:10px;flex-wrap:wrap;max-width:100%;}
.accordion-summary-side .tag{max-width:100%;overflow-wrap:anywhere;}
.accordion-trigger{display:inline-flex;align-items:center;gap:6px;padding:5px 8px;border-radius:999px;background:rgba(255,255,255,.04);border:1px solid rgba(255,255,255,.08);color:var(--text);font-family:"Space Grotesk","Outfit",sans-serif;font-size:9px;letter-spacing:.08em;text-transform:uppercase;}
.accordion-caret{width:26px;height:26px;border-radius:999px;display:grid;place-items:center;background:rgba(255,255,255,.05);border:1px solid rgba(255,255,255,.08);transition:transform .18s ease;}
.accordion[open] .accordion-caret{transform:rotate(180deg)}
.project-panel-head{display:flex;justify-content:space-between;align-items:flex-start;gap:14px;flex-wrap:wrap;margin-bottom:2px;}
.project-panel-meta{display:flex;gap:10px;align-items:center;flex-wrap:wrap;}
.project-panel-meta form{max-width:100%}
.project-panel-meta .btn-danger{max-width:100%}
.channel-name{overflow-wrap:anywhere;word-break:break-word;}
.channel-groups{display:grid;gap:8px}
.channel-group{border:1px solid rgba(255,255,255,.08);border-radius:16px;padding:12px;background:rgba(255,255,255,.04)}
.channel-header{display:flex;justify-content:space-between;align-items:center;gap:9px;margin-bottom:7px;flex-wrap:wrap}
.channel-header .channel-name{font-weight:600;color:var(--text)}
.channel-header form{margin:0;flex-shrink:0}
.task-list{list-style:none;margin:0;padding:0 0 0 18px;display:flex;flex-direction:column;gap:6px}
.task-list li{margin:0;color:var(--muted);font-size:14px}
.task-list li:before{content:"├─ ";margin-right:8px;opacity:.5}
.task-list li:last-child:before{content:"└─ "}
.project-channel-table td:last-child{width:1%;white-space:nowrap}
.project-channel-table .delete-form{display:flex;justify-content:flex-end}
.delete-modal{position:fixed;inset:0;display:none;align-items:center;justify-content:center;background:rgba(0,0,0,.72);padding:20px;z-index:1000;}
.delete-modal.open{display:flex}
.delete-box{width:min(100%, 480px);max-height:min(88vh,720px);overflow:auto;padding:16px;border-radius:20px;background:#141518;}
.forum-map-table{table-layout:fixed}
.forum-map-table th,.forum-map-table td{vertical-align:middle}
.forum-map-table tr>*:first-child{width:40%}
.forum-result-new{margin:12px 0 6px}
.forum-result-created{display:flex;flex-wrap:wrap;gap:8px;margin:0 0 12px;padding:0;list-style:none}
.forum-result-created li{padding:4px 10px;border:1px solid var(--border-default);border-radius:var(--status-radius);background:var(--surface-control);color:var(--color-content-muted);font-size:12px}
.forum-result-existing{margin-top:12px}
.forum-list-status{max-width:70ch}
@media(max-width:760px){.forum-map-table,.forum-map-table tbody{display:block;width:100%;min-width:0}.forum-map-table tr{display:grid;grid-template-columns:minmax(0,1fr);gap:6px;padding:10px 0;border-top:1px solid var(--line)}.forum-map-table tr:first-child{padding-top:0;border-top:0}.forum-map-table tr>*{display:block;width:auto;min-width:0;padding:0;border:0}}
.delete-title{margin:0 0 10px;font-size:18px;letter-spacing:-.03em;}
.delete-text{color:var(--muted);line-height:1.7;margin-bottom:14px;}
.delete-input{margin-top:10px;}
.inline-actions{display:flex;gap:10px;flex-wrap:wrap;align-items:center;}
.hidden{display:none !important}
.sr-only{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0,0,0,0);border:0;}
.sot-badge{display:flex;align-items:flex-start;gap:6px;padding:8px 11px;border-radius:10px;background:rgba(109,195,255,.08);border:1px solid rgba(109,195,255,.2);color:var(--text);font-size:.77rem;line-height:1.4;margin-bottom:4px}
.sot-badge .sot-icon{flex-shrink:0;font-size:1rem;margin-top:1px}
.sot-badge strong{color:#6dc3ff}
.notice-box{padding:8px 11px;border-radius:10px;background:rgba(142,207,139,.09);border:1px solid rgba(142,207,139,.25);color:var(--text);font-size:.77rem;line-height:1.45;margin-bottom:9px}
.notice-box strong{color:#8ecf8b}
.notice{margin:12px 0;padding:12px 14px;border:1px solid transparent;border-radius:10px;font-size:.875rem;line-height:1.45}
.notice-success{background:rgba(142,207,139,.12);border-color:rgba(142,207,139,.32);color:#d7f4d4}
.notice-error{background:rgba(255,106,80,.10);border-color:rgba(255,106,80,.30);color:#ffd3ca}
.setup-steps{display:flex;align-items:flex-start;gap:8px;margin-bottom:16px;padding:12px 0 4px}
.setup-step{display:flex;flex-direction:column;align-items:center;text-align:center;gap:6px;flex:1 1 0;min-width:0;font-size:.875rem}
.step-label{min-width:0;overflow-wrap:anywhere;line-height:1.3}
.step-num{width:26px;height:26px;border-radius:50%;display:flex;align-items:center;justify-content:center;font-weight:700;font-size:.8rem;flex-shrink:0}
.setup-step.done .step-num{background:#8ecf8b;color:#1a2a1a}
.setup-step.done .step-label{color:#8ecf8b}
.setup-step.active .step-num{background:#6dc3ff;color:#0d1a2a}
.setup-step.active .step-label{color:var(--text);font-weight:600}
.setup-step.pending .step-num{background:rgba(255,255,255,.12);color:var(--muted)}
.setup-step.pending .step-label{color:var(--muted)}
.setup-step.blocked .step-num{background:rgba(255,255,255,.12);color:var(--muted)}
.setup-step.blocked .step-label{color:var(--muted)}
.step-connector{flex:0 0 16px;height:2px;background:rgba(255,255,255,.1);margin-top:12px}
.workflow-overview{padding:16px;background:linear-gradient(180deg, rgba(255,255,255,.08), rgba(255,255,255,.03)),linear-gradient(135deg, rgba(109,195,255,.06), rgba(232,90,26,.05) 64%, transparent);}
.workflow-overview-head{margin-bottom:8px}
.workflow-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:9px;margin-top:9px}
.workflow-card{border-radius:16px;padding:12px 12px 13px;background:rgba(255,255,255,.04);border:1px solid rgba(255,255,255,.08);display:grid;gap:8px;align-content:start;min-height:158px}
.workflow-card h3{margin:0;font-size:14px;line-height:1.2}
.workflow-card p{margin:0}
.workflow-card-head{display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap}
.workflow-step-badge{width:24px;height:24px;border-radius:8px;display:grid;place-items:center;font-weight:700;font-family:"Space Grotesk","Outfit",sans-serif;background:rgba(255,255,255,.08);border:1px solid rgba(255,255,255,.1)}
.wizard-plan-card,.wizard-review-card{display:grid;gap:14px}.wizard-plan-card .page-heading{margin-bottom:0}.wizard-plan-table table{min-width:720px}.wizard-plan-table th,.wizard-plan-table td{vertical-align:middle}.wizard-plan-table tbody tr{transition:background .15s ease}.wizard-plan-table tbody tr.is-dragging{opacity:.45;background:rgba(255,141,72,.12)}.wizard-drag-handle{display:inline-flex;align-items:center;justify-content:center;width:24px;height:24px;margin-right:8px;border:1px solid rgba(255,255,255,.12);border-radius:7px;color:var(--muted);cursor:grab}.wizard-channel-input{width:calc(100% - 18px);min-width:120px}.wizard-channel-prefix{color:var(--muted-2);margin-right:4px}.wizard-move-controls{display:inline-flex;gap:3px;margin-left:8px}.wizard-move{min-width:28px;min-height:28px;padding:2px 7px;border:1px solid rgba(255,255,255,.12);border-radius:7px;background:rgba(255,255,255,.04);color:var(--muted);cursor:pointer}.wizard-move:hover,.wizard-move:focus-visible{color:var(--text);border-color:rgba(255,141,72,.7);background:rgba(255,141,72,.12)}.wizard-plan-status{display:inline-flex;align-items:center;margin-left:7px;padding:3px 8px;border-radius:999px;font-size:.72rem;line-height:1.25;white-space:nowrap}.wizard-plan-status-create{background:rgba(142,207,139,.1);color:#9ddd99}.wizard-plan-status-reuse{background:rgba(109,195,255,.1);color:#8bd2ff}.wizard-plan-status-conflict,.wizard-plan-status-blocked{background:rgba(255,141,72,.14);color:#ffc08b}.wizard-plan-actions{justify-content:flex-end}.wizard-connection-summary{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:10px;margin:0}.wizard-connection-summary>div{padding:12px 14px;border:1px solid rgba(255,255,255,.08);border-radius:12px;background:rgba(255,255,255,.035)}.wizard-connection-summary dt{color:var(--muted-2);font-size:.72rem;margin-bottom:5px}.wizard-connection-summary dd{margin:0;font-weight:650;overflow-wrap:anywhere}.wizard-count-summary{margin:0;padding:12px 14px;border-left:3px solid var(--accent-2);background:rgba(232,90,26,.08);font-weight:650}.wizard-final-channel-list{display:grid;gap:6px;margin:0;padding-left:28px}.wizard-final-channel-list li{padding:7px 10px;border-radius:9px;background:rgba(255,255,255,.035);overflow-wrap:anywhere}.wizard-final-channel-list code{color:var(--text)}.wizard-confirm-control{display:flex;align-items:center;gap:8px;padding:8px 0;font-size:.86rem}.wizard-confirm-control input{width:16px;height:16px;margin:0;appearance:auto;accent-color:var(--accent-2);outline:none}.wizard-confirm-control input:focus-visible{outline:2px solid var(--accent-2);outline-offset:3px}.wizard-confirm-control:focus-within{outline:none}
.workflow-card-actions{margin-top:auto}
.workflow-card-actions .btn-ghost{width:100%;justify-content:center}
.workflow-card-done{border-color:rgba(142,207,139,.28);background:rgba(142,207,139,.07)}
.workflow-card-done .workflow-step-badge{background:rgba(142,207,139,.18);color:#d7f4d4;border-color:rgba(142,207,139,.3)}
.workflow-card-active{border-color:rgba(109,195,255,.3);background:linear-gradient(180deg, rgba(109,195,255,.12), rgba(109,195,255,.04));box-shadow:0 0 0 1px rgba(109,195,255,.12) inset}
.workflow-card-active .workflow-step-badge{background:rgba(109,195,255,.22);color:#e9f7ff;border-color:rgba(109,195,255,.32)}
.workflow-card-pending{border-color:rgba(255,255,255,.08);background:rgba(255,255,255,.03)}
.workflow-card-pending .workflow-step-badge{color:var(--muted)}
.workflow-card-emphasis{transform:translateY(-2px)}
.workflow-primary{border:1px solid rgba(109,195,255,.22);box-shadow:0 0 0 1px rgba(109,195,255,.1) inset;background:linear-gradient(180deg, rgba(109,195,255,.08), rgba(255,255,255,.03))}
.workflow-routing-form{border:1px solid rgba(255,141,72,.24);box-shadow:0 0 0 1px rgba(255,141,72,.1) inset;background:linear-gradient(180deg, rgba(255,141,72,.08), rgba(255,255,255,.03))}
.workflow-status-card{background:linear-gradient(180deg, rgba(255,255,255,.05), rgba(255,255,255,.03))}
.channel-preview-box{padding:10px 11px;border-radius:10px;background:rgba(109,195,255,.06);border:1px solid rgba(109,195,255,.15);margin-bottom:4px}
.preview-title{font-size:.82rem;color:#6dc3ff;font-weight:600;text-transform:uppercase;letter-spacing:.08em;margin-bottom:10px}
.preview-channels{display:flex;flex-direction:column;gap:6px}
.preview-channel{display:flex;gap:10px;align-items:baseline;font-size:.88rem}
.preview-ch-name{color:var(--text);font-weight:600;min-width:180px;flex-shrink:0}
.preview-tasks{color:var(--muted);font-size:.82rem}
.setup-inventory{display:flex;flex-direction:column;gap:16px;padding:4px 0}
.inventory-group{}
.inventory-label{font-size:.8rem;font-weight:700;text-transform:uppercase;letter-spacing:.1em;margin-bottom:6px}
.inventory-label.ok{color:#8ecf8b}
.inventory-label.fail{color:#ff6a50}
.inventory-label.warn{color:#ffc850}
.inventory-label.rolled{color:#b8b5ae}
.inventory-list{list-style:none;margin:0;padding:0 0 0 16px;display:flex;flex-direction:column;gap:4px;font-size:.88rem}
@media (max-width:1100px){.dashboard-menu-grid{grid-template-columns:repeat(3,minmax(0,1fr))}}
@media (max-width:760px){.top-actions{align-items:flex-start}}
@media (max-width:960px){.topbar{flex-wrap:wrap}.top-actions{flex:1 1 100%;justify-content:flex-end}.page-card{padding:14px}.page-heading{flex-direction:column}.dashboard-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.dashboard-summary-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.dashboard-lower-grid{grid-template-columns:1fr}.dashboard-menu-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.workflow-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media (max-width:640px){.shell{padding:12px 9px 32px}.topbar{gap:10px;align-items:flex-start}.top-actions{width:100%;gap:6px;justify-content:flex-start;align-items:stretch}.top-actions nav{flex:1 1 100%;width:100%}.brand-title{font-size:21px}.page-heading h1{font-size:22px}.dashboard-intro{flex-direction:column;gap:8px}.dashboard-cta{align-items:stretch;flex-direction:column;padding:15px}.dashboard-cta-action{width:100%}.dashboard-menu-grid{grid-template-columns:1fr}.dashboard-summary-grid{grid-template-columns:1fr}.dashboard-queue-row{grid-template-columns:1fr;gap:8px}.dashboard-queue-row .btn-ghost{justify-self:start}.page-card{width:auto!important;max-width:100%!important;margin-left:0!important;margin-right:0!important}.section-card{padding:12px;min-width:0}.dashboard-grid,.metric-grid,.form-grid,.workflow-grid{grid-template-columns:1fr}.form-span-2{grid-column:auto}.nav-card{width:100%;justify-content:flex-start}.nav-chip{flex:1 1 auto;justify-content:center}.btn,.btn-sm,.btn-ghost,.btn-danger{max-width:100%;white-space:normal}.accordion{border-radius:16px}.accordion summary{padding:11px}.accordion-body{padding:0 9px 11px}.accordion-summary-main{flex-basis:100%}.accordion-summary-side{width:100%;justify-content:flex-start}.accordion-trigger{width:100%;justify-content:space-between}.project-panel-head{flex-direction:column}.project-panel-meta{width:100%;gap:8px}.project-panel-meta .tag{max-width:100%;white-space:normal}.project-panel-meta form,.project-panel-meta .btn-danger{width:100%}.table-wrap{margin:0 -2px}.project-channel-table{overflow:visible;background:transparent;border:none}.project-channel-table thead{display:none}.project-channel-table table,.project-channel-table tbody,.project-channel-table tr,.project-channel-table td{display:block;width:100%}.project-channel-table tr{margin:0 0 8px;padding:8px;border:1px solid rgba(255,255,255,.08);border-radius:14px;background:rgba(255,255,255,.035)}.project-channel-table td{padding:5px 0;border-bottom:none}.project-channel-table td::before{content:attr(data-label);display:block;margin-bottom:4px;color:var(--muted-2);font-size:10px;text-transform:uppercase;letter-spacing:.14em;font-family:"Space Grotesk","Outfit",sans-serif}.project-channel-table td:last-child{white-space:normal}.project-channel-table .delete-form{justify-content:stretch}.project-channel-table .delete-form .btn-danger{width:100%}.delete-modal{padding:9px}.delete-box{padding:12px;border-radius:15px}.delete-result-summary>div{grid-template-columns:1fr;gap:4px}.delete-result-summary>div{padding:9px 0}.delete-result-summary dd{font-size:14px}.metric-value-host{font-size:14px}.workflow-overview{padding:12px}.workflow-card{min-height:auto}.setup-steps{gap:6px}}
@media (max-height:640px){.login-page{align-items:flex-start;min-height:auto}}
@media (max-width:480px){.setup-steps{display:grid;grid-template-columns:1fr;gap:6px}.setup-steps .step-connector{width:2px;height:8px;min-width:2px;margin:0 0 0 12px}.setup-step{min-height:28px;flex-direction:row;align-items:center;text-align:left}}
@media (max-width:480px){.section-card{padding:9px;box-shadow:none}.glass{box-shadow:none}.shell{padding:7px 6px 28px}.hint{font-size:.76rem}.metric-label{font-size:.7rem}.metric-value{font-size:1.05rem}.section-card h3{font-size:.92rem}.table-wrap table{font-size:.75rem}.field-help,.field-label{font-size:.76rem}}
@media (max-width:960px){.primary-nav{min-width:0;max-width:100%;overflow:hidden}.primary-nav .nav-card{flex-wrap:nowrap;max-width:100%;overflow-x:auto;overflow-y:hidden;scrollbar-width:thin;overscroll-behavior-x:contain}.primary-nav .nav-chip{flex:0 0 auto}}
.dashboard-status-chip.warn{border-color:rgba(255,200,80,.34);background:rgba(255,200,80,.12);color:#ffd978}.dashboard-status-chip.bad{border-color:rgba(255,106,80,.28);background:rgba(255,106,80,.08);color:#ffd3ca}
@media (max-width:640px){.top-actions{flex-direction:column;align-items:stretch}.top-actions nav{width:100%;flex:0 0 auto}.lang-select{align-self:flex-start}}
@media (max-width:760px){.primary-nav>.nav-card{display:none}.primary-nav>.mobile-nav{display:block;max-width:100%;overflow:visible}.primary-nav>.mobile-nav .nav-card{display:grid;grid-template-columns:1fr;max-width:none;overflow:visible}}
 :root{--space-1:4px;--space-2:8px;--space-3:12px;--space-4:16px;--space-5:24px;--space-6:32px;--space-action-section:24px}.dashboard-menu-card{min-height:226px;padding:20px}.dashboard-menu-status{display:flex;flex-wrap:wrap;gap:6px;margin-top:auto}.dashboard-status-chip{display:inline-flex;align-items:center;min-height:24px;padding:3px 8px;border:1px solid rgba(255,255,255,.14);border-radius:999px;background:rgba(255,255,255,.06);color:var(--muted);font-size:11px;font-weight:700;line-height:1.2}.dashboard-status-chip.ok{border-color:rgba(142,207,139,.28);background:rgba(142,207,139,.12);color:#a6e0a2}.dashboard-status-chip.warning{border-color:rgba(255,200,80,.34);background:rgba(255,200,80,.12);color:#ffd978}.dashboard-status-chip.muted{color:var(--muted-2)}.dashboard-menu-card .dashboard-menu-arrow{margin-top:0}.wizard-connection-summary{grid-template-columns:1fr}.wizard-plan-table table{min-width:650px}.wizard-plan-actions{justify-content:flex-start}
 .dashboard-menu-status{display:flex;align-items:center;flex-wrap:wrap;row-gap:4px;gap:6px;margin-top:auto;min-width:0}.dashboard-status-chip{white-space:nowrap}.dashboard-service-status{display:flex;align-items:center;justify-content:flex-start;gap:24px;width:100%;min-width:0}.dashboard-service-status>span{display:flex;align-items:center;gap:8px;min-width:0;flex:0 0 auto}.dashboard-service-status strong{font-size:11px;color:var(--muted)}.api-observation-card{display:grid;gap:8px}.api-observation-summary{display:flex;align-items:center;justify-content:space-between;gap:8px}.api-observation-latency{display:grid;gap:2px;font-variant-numeric:tabular-nums;color:var(--muted)}.api-observation-latency strong{font-size:20px;line-height:1.1;color:var(--text)}.api-observation-label{font-size:12px;color:var(--muted)}.api-observation-meta{font-size:11px;color:var(--muted-2)}.api-observation-not-checked{padding:20px 0;color:var(--muted)}.api-sparkline{display:block;width:100%;height:104px;border-radius:8px;background:rgba(255,255,255,.025)}.system-live-indicator{display:inline-flex;align-items:center;gap:6px;color:var(--muted-2);font-size:11px;white-space:nowrap}.system-live-indicator i{width:7px;height:7px;border-radius:50%;background:#8ecf8b;box-shadow:0 0 0 3px rgba(142,207,139,.1)}.telemetry-window-actions{display:flex;align-items:center;gap:12px}.telemetry-window-control{display:inline-flex;align-items:center;gap:6px;color:var(--muted-2);font-size:11px;white-space:nowrap}.telemetry-window-control select{width:auto;min-width:8rem;padding:6px 28px 6px 9px;border-radius:8px;font-size:12px}.system-observability,.pipeline-health,.system-issues{margin-top:0}.system-observability-grid{gap:16px}.pipeline-health-grid{gap:16px;margin-top:16px}.system-status-sections{gap:24px}.connections-edit-grid{gap:16px}.dashboard-menu-wrap,.section-stack{gap:24px}.button-row.connections-actions,.button-row.connections-navigation{gap:12px;margin-top:var(--space-action-section,24px)}.connections-edit-grid .connections-actions{margin-top:var(--space-action-section,24px)}.status-pill.success{color:#d7f4d4;border-color:rgba(142,207,139,.28);background:rgba(142,207,139,.08)}.status-pill.warning{color:#fff1c4;border-color:rgba(255,200,80,.3);background:rgba(255,200,80,.1)}.status-pill.danger,.status-pill.blocked{color:#ffd3ca;border-color:rgba(255,106,80,.28);background:rgba(255,106,80,.08)}.status-pill.neutral{color:var(--muted);border-color:rgba(255,255,255,.12);background:rgba(255,255,255,.04)}
 @media (max-width:760px){.dashboard-service-status{gap:12px;flex-wrap:wrap}.telemetry-window-actions{align-items:flex-start;flex-direction:column;gap:8px}.telemetry-window-control{width:100%;justify-content:space-between}.telemetry-window-control select{flex:1}}
  @media (max-width:640px){.dashboard-menu-status{flex-wrap:wrap}.dashboard-service-status{flex-wrap:wrap;gap:8px}}
  /* Current IA order follows the source DOM; clear the obsolete visual reordering rules. */
  .section-stack>.dashboard-intro,.section-stack>.dashboard-summary-grid,.section-stack>.dashboard-queue,.section-stack>.dashboard-cta,.section-stack>.dashboard-menu,.section-stack>.dashboard-menu-wrap,.section-stack>.dashboard-lower-grid{order:initial}
  .dashboard-service-status{display:grid;gap:8px;width:100%;min-width:0}
  .dashboard-service-status>span{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:8px;min-width:0}
  .dashboard-service-status strong{min-width:0;color:var(--muted);font-size:11px}
  .api-observation-card{grid-template-rows:auto minmax(0,1fr);min-width:0;min-height:224px}
  .api-observation-details{display:flex;min-height:168px;flex-direction:column}
  .api-observation-details .api-observation-latency{min-height:58px}
  .api-observation-details .api-sparkline{margin-top:auto}
  .api-observation-details .api-observation-latency{min-height:64px;gap:4px}
  .api-observation-details .api-observation-latency strong{font-size:24px;line-height:1.05;letter-spacing:-.02em}
  .api-observation-details .api-observation-meta{min-height:16px}
  .api-observation-details .api-sparkline{margin-top:8px}
  .api-sparkline{height:auto;aspect-ratio:466 / 104}
  .api-sparkline-row{display:grid;grid-template-columns:var(--sparkline-axis-label-width,40px) minmax(0,1fr);gap:var(--sparkline-axis-gap,4px);align-items:stretch;min-width:0}
  .api-sparkline-y-labels{position:relative;height:104px;min-width:0;color:var(--muted-2);font-size:12px;line-height:1;font-variant-numeric:tabular-nums;text-align:left}
  .api-sparkline-y-label{position:absolute;left:0;right:auto;white-space:nowrap}
  .api-sparkline-y-label-max{top:4px}.api-sparkline-y-label-min{top:76px}
  .api-sparkline-row .api-sparkline{min-width:0;width:100%;height:104px;aspect-ratio:auto}
  .system-status-sections .system-observability-grid h3,.system-status-sections .pipeline-health-heading h3{font-size:16px}
  .system-status-sections .api-observation-latency strong{font-size:22px}
  .system-status-sections .api-observation-label,.system-status-sections .pipeline-health-item .field-help{font-size:13px}
  .system-status-sections .api-observation-meta{font-size:12px}
  .system-status-sections .api-sparkline .chart-axis-label,.system-status-sections .api-sparkline .chart-tick,.system-status-sections .api-sparkline .chart-time-label{font-size:9px}
  @media (prefers-reduced-motion: reduce){
   body::before{animation:none!important}
   .tile,.section-card,.page-card{animation:none!important}
   .nav-chip,.home-link,.action-link,.tile,.dashboard-menu-card,.accordion-caret,.wizard-plan-table tbody tr,input:not([type="checkbox"]):not([type="radio"]),select,textarea,.btn,.btn-sm,.btn-ghost,.btn-danger{transition:none!important}
   .nav-chip:hover,.home-link:hover,.action-link:hover,.tile:hover,.dashboard-menu-card:hover,.dashboard-menu-card:focus-visible{transform:none!important}
  }
  html[lang="ja"] label,html[lang="ja"] th,html[lang="ja"] .metric-label,html[lang="ja"] .accordion-trigger,html[lang="ja"] .preview-title,html[lang="ja"] .inventory-label,html[lang="ja"] .connection-state-label{text-transform:none;letter-spacing:0}
  html[lang="ja"] .btn,html[lang="ja"] .btn-sm,html[lang="ja"] .btn-ghost,html[lang="ja"] .btn-danger{letter-spacing:0;text-transform:none}

  /* Phase 2 screen hierarchy: quiet containers, explicit focal actions, and scan-first rows. */
  .dashboard-cta{border:1px solid var(--accent-2);box-shadow:none;background:rgba(232,90,26,.09);padding:16px 18px}
  .dashboard-summary-grid{grid-template-columns:repeat(4,minmax(0,1fr));gap:0;border-top:1px solid var(--line);border-bottom:1px solid var(--line);background:transparent}
  .dashboard-summary-grid .metric-card{border:0;border-right:1px solid var(--line);border-radius:0;background:transparent;box-shadow:none;padding:12px 14px}
  .dashboard-summary-grid .metric-card:last-child{border-right:0}
  .dashboard-summary-grid .metric-label{font-size:11px}
  .dashboard-summary-grid .metric-value{font-size:22px}
  .dashboard-menu-wrap{gap:18px}.dashboard-menu-grid{grid-template-columns:repeat(5,minmax(0,1fr));gap:0;border-top:1px solid var(--line);border-bottom:1px solid var(--line)}
  .dashboard-menu-card{min-height:108px;padding:13px 12px;border:0;border-right:1px solid var(--line);border-radius:0;background:transparent;box-shadow:none}
  .dashboard-menu-card:last-child{border-right:0}
  .dashboard-menu-card:hover,.dashboard-menu-card:focus-visible{transform:none;background:rgba(255,141,72,.07)}
  .dashboard-menu-icon{width:30px;height:30px;border-radius:9px;background:rgba(255,255,255,.06);border-color:var(--line);font-size:12px}
  .dashboard-menu-copy{gap:5px}.dashboard-menu-copy strong{font-size:16px}.dashboard-menu-status{gap:4px}.dashboard-status-chip{min-height:22px;padding:2px 6px;font-size:10px}
  .production-list{display:grid;gap:8px}.production-list-item{display:grid;grid-template-columns:minmax(0,1fr) minmax(12rem,auto) auto;align-items:center;gap:18px;padding:14px 16px;border-radius:12px;box-shadow:none;background:rgba(255,255,255,.025)}
  .production-list-item h2{margin:0;overflow-wrap:anywhere}.production-list-item .field-help{margin:3px 0 0}.production-list-state{display:grid;gap:3px;justify-items:start;min-width:0}.production-list-state .field-help{font-size:11px;overflow-wrap:anywhere}
  .connections-summary-grid,.connections-edit-grid{gap:20px}.connections-summary-grid>.connections-card,.connections-edit-grid>.connections-card{border:0;border-top:2px solid var(--line);border-radius:0;padding:14px 0;background:transparent;box-shadow:none}
  .connections-edit-grid>.connections-card{border-top-color:rgba(109,195,255,.35)}.connections-summary-grid .connections-card-header,.connections-edit-grid .connections-card-header{margin-bottom:8px}
  .user-linking-page>.section-card:first-of-type{border-left:3px solid rgba(109,195,255,.45);border-radius:0;background:transparent;box-shadow:none;padding:12px 16px}
  .user-linking-table{box-shadow:none;background:transparent;border-radius:0;border-left:0;border-right:0}.user-linking-table tr{background:transparent}
  .audit-log-table{box-shadow:none;background:transparent;border-radius:0;border-left:0;border-right:0}.audit-log-table th{font-size:11px}.audit-log-table td{padding:8px 10px}.audit-log-table tbody tr:hover{background:rgba(255,255,255,.025)}
  .system-status-sections{gap:16px}.system-status-sections>.system-overall-summary{border-left:3px solid rgba(109,195,255,.5);border-radius:0;background:transparent;box-shadow:none;padding:14px 16px}
  .system-status-sections>.system-observability,.system-status-sections>.pipeline-health,.system-status-sections>.system-issues{box-shadow:none}.system-observability-grid{gap:24px}.system-observability-grid article{border:0;border-top:1px solid var(--line);border-radius:0;background:transparent;padding:14px 0}.api-observation-card{padding-top:4px}.pipeline-health-grid{grid-template-columns:1fr;gap:0;border-top:1px solid var(--line)}.pipeline-health-item{border:0;border-bottom:1px solid var(--line);border-radius:0;background:transparent;padding:14px 0}
  .wizard-plan-card,.wizard-review-card{gap:12px}.wizard-plan-card .wizard-plan-table{border-radius:10px}.wizard-review-card .wizard-connection-summary>div{border:0;border-bottom:1px solid var(--line);border-radius:0;background:transparent;padding:10px 0}.wizard-review-card .wizard-count-summary{border-left:3px solid var(--accent-2);background:rgba(232,90,26,.08)}.wizard-confirm-form{border-top:2px solid rgba(255,141,72,.4);padding-top:14px}.wizard-confirm-form .button-row{justify-content:flex-end}
  .wizard-move,.wizard-exclude{min-width:44px;min-height:44px}
main:has(.page-card[style*="520px"]) .page-card{box-shadow:none;background:var(--panel);padding:24px}.public-surface main:has(.page-card[style*="520px"]) .section-card{border:0;background:transparent;box-shadow:none;padding:0}
body.login-surface main:has(.login-card[style*="520px"]) .login-card{background:#111214}
  @media(max-width:960px){.dashboard-menu-grid{grid-template-columns:repeat(3,minmax(0,1fr))}.production-list-item{grid-template-columns:minmax(0,1fr) auto}.production-list-item>a{grid-column:2;grid-row:1 / span 2}.dashboard-summary-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.dashboard-summary-grid .metric-card:nth-child(2){border-right:0}.dashboard-summary-grid .metric-card:nth-child(-n+2){border-bottom:1px solid var(--line)}}
  @media(max-width:640px){.dashboard-summary-grid{grid-template-columns:1fr}.dashboard-summary-grid .metric-card{border-right:0;border-bottom:1px solid var(--line)}.dashboard-summary-grid .metric-card:last-child{border-bottom:0}.dashboard-menu-grid{grid-template-columns:1fr}.dashboard-menu-card{min-height:82px;border-right:0;border-bottom:1px solid var(--line)}.dashboard-menu-card:last-child{border-bottom:0}.production-list-item{grid-template-columns:1fr;gap:8px}.production-list-item>a{grid-column:auto;grid-row:auto;width:100%}.production-list-state{grid-template-columns:auto minmax(0,1fr);align-items:center;gap:8px}.wizard-confirm-form .button-row{justify-content:flex-start}.user-linking-page>.section-card:first-of-type{padding:10px 12px}}
  .system-status-sections>.system-observability,.system-status-sections>.pipeline-health,.system-status-sections>.section-card[aria-labelledby="system-issues-title"],.system-status-sections>.production-visibility{border:0;border-top:1px solid var(--line);border-radius:0;background:transparent;padding:16px 0;box-shadow:none}
  .system-status-sections>.system-observability{border-top:0;padding-top:0}
  .system-status-sections>.section-stack>.pipeline-health,.system-status-sections>.section-stack>.section-card[aria-labelledby="system-issues-title"],.system-status-sections>.section-stack>.production-visibility{border:0;border-top:1px solid var(--line);border-radius:0;background:transparent;padding:16px 0;box-shadow:none}
  .api-sparkline .telemetry-line{fill:none;stroke:var(--accent);stroke-width:2;stroke-linecap:round;stroke-linejoin:round}
  .api-sparkline .chart-guide{stroke:var(--line);stroke-width:1;stroke-dasharray:2 4}
  /* Phase 8 consistency tokens: one title rhythm and one quiet semantic chrome. */
  :root{--title-size:28px;--title-weight:600;--title-leading:1.15;--title-spacing:-.025em;--section-title-size:20px;--section-title-weight:600;--section-title-leading:1.2;--section-title-spacing:-.018em;--panel-padding:16px;--panel-radius:var(--radius-md)}
  main h1,.page-heading h1{font-family:"Outfit","Noto Sans JP",sans-serif;font-size:var(--title-size);font-weight:var(--title-weight);line-height:var(--title-leading);letter-spacing:var(--title-spacing);margin:0}
  main h2,.section-card h2,.page-card h2{font-size:var(--section-title-size);font-weight:var(--section-title-weight);line-height:var(--section-title-leading);letter-spacing:var(--section-title-spacing);margin:0 0 8px}
  main h3,.section-card h3,.page-card h3{font-size:16px;font-weight:var(--section-title-weight);line-height:var(--section-title-leading);letter-spacing:-.012em;margin:0 0 6px}
  .page-card>.page-heading{margin-bottom:var(--space-section)}
  @media(max-width:640px){.page-heading h1{font-size:var(--title-size)}}
  main>.section-stack,.main-content>.section-stack{gap:var(--space-section)}
  .section-card,.page-card{border-radius:var(--panel-radius);padding:var(--panel-padding);border-color:var(--border-default)}
  .section-stack>.production-list-intro{margin:0;color:var(--muted);line-height:1.6}
  .connections-summary-grid>.connections-card,.connections-edit-grid>.connections-card{border:1px solid var(--border-default);border-radius:var(--panel-radius);padding:var(--panel-padding);background:var(--surface-subtle);box-shadow:none}
  .system-status-sections>.system-overall-summary,.user-linking-page>.section-card:first-of-type{border-left:0;border-top:1px solid var(--border-default);border-radius:0;background:transparent;box-shadow:none}
  .connections-summary-grid>.connections-card,.connections-edit-grid>.connections-card{border-top:1px solid var(--border-default)}
  .api-observation-card{min-height:224px}
  .api-sparkline{height:104px;aspect-ratio:auto;border-radius:var(--radius-sm)}
  .api-sparkline-row{grid-template-columns:var(--sparkline-axis-label-width,40px) minmax(0,1fr);gap:var(--sparkline-axis-gap,4px)}
  .api-sparkline .telemetry-line{stroke-width:2}

  /* Phase 9 interaction grammar: stable surfaces, one focus treatment, no hover jumps. */
  :root{--interaction-hover:rgba(255,255,255,.08);--interaction-border:rgba(255,141,72,.62);--interaction-focus:var(--border-focus);--divider-color:var(--line);--divider-width:1px;--sparkline-axis-gap:2px;--sparkline-axis-label-width:40px}
  .nav-chip,.home-link,.action-link,.btn,.btn-sm,.btn-ghost,.btn-danger,.routing-row-menu summary,.wizard-exclude,.advanced-details summary{transition:color .18s ease,background-color .18s ease,border-color .18s ease,box-shadow .18s ease,opacity .18s ease}
  .nav-chip:hover,.home-link:hover,.action-link:hover,.btn:hover,.btn-sm:hover,.btn-ghost:hover,.btn-danger:hover,.routing-row-menu summary:hover,.wizard-exclude:hover,.advanced-details summary:hover{transform:none!important}
  .nav-chip:hover,.home-link:hover,.action-link:hover,.btn-ghost:hover,.routing-row-menu summary:hover,.wizard-exclude:hover{color:var(--text);background:var(--interaction-hover);border-color:var(--interaction-border)}
  .btn:hover,.btn-sm:hover{box-shadow:none;filter:brightness(1.06)}
  .btn:active,.btn-sm:active{filter:brightness(.94)}
  .btn-ghost:active,.btn-danger:active{opacity:.85}
  .btn-danger:hover{background:rgba(255,106,80,.24);border-color:rgba(255,106,80,.58)}
  .nav-chip:focus-visible,.home-link:focus-visible,.action-link:focus-visible,.btn:focus-visible,.btn-sm:focus-visible,.btn-ghost:focus-visible,.btn-danger:focus-visible,.routing-row-menu summary:focus-visible,.wizard-exclude:focus-visible,.advanced-details summary:focus-visible{outline:3px solid var(--interaction-focus);outline-offset:3px}
  .nav-chip.active,.nav-chip[aria-current="page"]{color:var(--text);background:var(--interaction-hover);border-color:rgba(255,141,72,.46);box-shadow:none;transform:none}
  .dashboard-menu-card:hover,.dashboard-menu-card:focus,.dashboard-menu-card:focus-visible,.dashboard-menu-card:active,.dashboard-menu-card[aria-current="page"]{border-color:var(--line);border-right-color:var(--line);border-inline-end-color:var(--line);box-shadow:none;transform:none}
  .status-pill,.status-badge{max-width:100%;overflow-wrap:anywhere}
  .system-status-sections .api-observation-meta{font-size:14px}
  .system-status-sections .api-sparkline .chart-axis-label,.system-status-sections .api-sparkline .chart-tick,.system-status-sections .api-sparkline .chart-time-label{font-size:12px}
  .system-status-sections{gap:var(--space-section)}
  .system-overall-summary{display:flex;align-items:center;gap:12px;min-height:44px;padding:10px 0;border-bottom:var(--divider-width) solid var(--divider-color)}
  .system-overall-label{font-size:14px;font-weight:600;color:var(--text)}
  .system-overall-hint{min-width:0;color:var(--muted);font-size:12px;overflow-wrap:anywhere}
  .system-status-sections>.system-observability,.system-status-sections>.pipeline-health,.system-status-sections>.section-card[aria-labelledby="system-issues-title"],.system-status-sections>.production-visibility{border:0;border-top:var(--divider-width) solid var(--divider-color);border-radius:0;background:transparent;padding:20px 0 0;box-shadow:none}
  .system-status-sections>.system-observability{border-top:0;padding-top:0}
  .system-status-sections .system-observability-grid>article{background:transparent;border:0;border-radius:0;box-shadow:none}
  .system-status-sections .system-observability-grid{grid-template-columns:repeat(2,minmax(0,1fr));gap:32px}
  .system-status-sections .system-observability-grid>article{border:0;border-top:var(--divider-width) solid var(--divider-color);border-radius:0;background:transparent;padding:14px 0 0}
  .system-status-sections .pipeline-health-grid{display:grid;grid-template-columns:1fr;gap:0;margin-top:8px;border-top:var(--divider-width) solid var(--divider-color)}
  .system-status-sections .pipeline-health-item{border:0;border-bottom:var(--divider-width) solid var(--divider-color);border-radius:0;background:transparent;padding:14px 0;box-shadow:none}
  .system-status-sections .pipeline-health-item{grid-template-columns:minmax(0,1fr) auto;align-items:start;gap:12px}
  .system-status-sections .pipeline-health-copy{min-width:0}
  .system-status-sections .pipeline-health-copy h3{margin:0 0 6px}
  .system-status-sections .pipeline-health-controls{display:flex;align-items:center;justify-content:flex-end;gap:12px;min-width:0}
  .system-status-sections .pipeline-health-action{align-self:center}
  .system-status-sections .pipeline-health-item:last-child{border-bottom:0}
  .system-status-sections .pipeline-health-item{grid-template-columns:minmax(0,1fr) auto auto;align-items:start;column-gap:12px;row-gap:10px}
  .system-status-sections .pipeline-health-item>.status-badge{grid-column:2;grid-row:1;align-self:start;justify-self:end;white-space:nowrap}
  .system-status-sections .api-sparkline:focus-visible{outline:3px solid var(--interaction-focus);outline-offset:3px}
  .system-status-sections .sparkline-hover-guide{stroke:rgba(255,141,72,.45);stroke-width:1;stroke-dasharray:2 3;pointer-events:none}
  .system-status-sections .sparkline-hover-marker{fill:var(--accent-2);stroke:var(--surface);stroke-width:1.5;pointer-events:none}
  .system-status-sections .sparkline-tooltip-background{fill:var(--surface);stroke:rgba(255,141,72,.55);stroke-width:1;rx:5;pointer-events:none}
  .system-status-sections .sparkline-tooltip-text{fill:var(--text);font-size:10px;font-variant-numeric:tabular-nums;pointer-events:none}
  @media(max-width:760px){.system-overall-summary{align-items:flex-start;flex-wrap:wrap}.system-overall-hint{flex-basis:100%;}.system-status-sections .system-observability-grid{grid-template-columns:1fr;gap:0}.system-status-sections .system-observability-grid>article:first-child{border-top:0}.system-status-sections>.system-observability,.system-status-sections>.pipeline-health,.system-status-sections>.section-card[aria-labelledby="system-issues-title"]{padding-top:16px}.system-status-sections .pipeline-health-controls{flex-wrap:wrap;justify-content:flex-end}}
  /* Phase 10 B: the system page uses one semantic section boundary and quiet row dividers. */
  .system-status-sections>.system-observability,.system-status-sections>.section-stack{gap:var(--space-section)}
  .system-status-sections{--system-status-content-inset:var(--space-4)}
  .system-status-sections>.system-observability>.page-heading,.system-status-sections>.pipeline-health>.page-heading,.system-status-sections>.system-issues>.page-heading{padding-inline:var(--system-status-content-inset)}
  .system-status-sections>.system-observability>.page-heading{padding-block-start:var(--system-status-content-inset)}
  .system-status-sections>.section-stack>.pipeline-health>.page-heading,.system-status-sections>.section-stack>.system-issues>.page-heading{padding-inline:var(--system-status-content-inset)}
  .system-status-sections .system-observability-grid>article{padding-inline:var(--system-status-content-inset)}
  .system-status-sections .pipeline-health-item{padding-inline:var(--system-status-content-inset)}
  .system-status-sections>.system-issues>.empty{margin-inline:var(--system-status-content-inset)}
  .system-status-sections>.section-stack>.system-issues>.empty{margin-inline:var(--system-status-content-inset)}
  .system-status-sections .system-observability-grid>article{min-width:0}
  .system-status-sections .pipeline-health-item{min-width:0}
  /* Phase 20: explicit vertical rhythm for the three System Status sections. */
  :root{--system-status-page-title-to-section:var(--space-5);--system-status-heading-to-content:var(--space-3);--system-status-internal-item-gap:var(--space-2);--system-status-section-to-section:var(--space-5)}
  .page-card:has(.system-status-sections)>.page-heading{margin-bottom:var(--system-status-page-title-to-section)}
  .system-status-sections{gap:var(--system-status-section-to-section)}
  .system-status-sections>.system-observability,.system-status-sections>.section-stack{gap:var(--system-status-section-to-section)}
  .system-status-sections>.system-observability>.page-heading,.system-status-sections>.section-stack>.pipeline-health>.page-heading,.system-status-sections>.section-stack>.system-issues>.page-heading{margin-bottom:0}
  .system-status-sections>.system-observability>.page-heading h2,.system-status-sections>.section-stack>.pipeline-health>.page-heading h2,.system-status-sections>.section-stack>.system-issues>.page-heading h2{margin-bottom:0}
  .system-status-sections .system-observability-grid{row-gap:var(--system-status-internal-item-gap)}
  .system-status-sections .system-observability-grid>article{gap:var(--system-status-internal-item-gap)}
  .system-status-sections .pipeline-health-grid{margin-top:var(--system-status-heading-to-content);row-gap:0}
  .system-status-sections .pipeline-health-item{padding-block:var(--system-status-heading-to-content)}
  .system-status-sections>.section-stack>.system-issues>.empty{margin-top:var(--system-status-heading-to-content)}
  @media(max-width:760px){.system-status-sections>.system-observability,.system-status-sections>.section-stack>.pipeline-health,.system-status-sections>.section-stack>.system-issues{padding-top:var(--system-status-heading-to-content)}.system-status-sections>.system-observability{padding-top:0}}
  /* The lower System Status sections (liveness, handoff attention, exception
     queue, per-production visibility) share the upper sections' flat pattern:
     a divider instead of a glass card, the same content inset, and the same
     heading-to-content rhythm. */
  .system-status-sections .handoff-attention ul{display:grid;gap:8px;margin:0;padding:0;list-style:none}
  .system-status-sections .handoff-attention ul li{padding:10px 0;border-bottom:1px solid var(--line)}
  .system-status-sections .handoff-attention ul li:last-child{border-bottom:0}
  .system-status-sections>.liveness,.system-status-sections>.handoff-attention,.system-status-sections>.admin-exceptions,.system-status-sections>.section-stack>.liveness,.system-status-sections>.section-stack>.handoff-attention,.system-status-sections>.section-stack>.admin-exceptions{border:0;border-top:var(--divider-width) solid var(--divider-color);border-radius:0;background:transparent;padding:20px 0 0;box-shadow:none}
  .system-status-sections>.section-stack>.liveness>.page-heading,.system-status-sections>.section-stack>.handoff-attention>.page-heading,.system-status-sections>.section-stack>.admin-exceptions>.page-heading,.system-status-sections>.section-stack>.production-visibility>.page-heading{padding-inline:var(--system-status-content-inset);margin-bottom:0}
  .system-status-sections>.section-stack>.liveness>.data-table,.system-status-sections>.section-stack>.admin-exceptions>.data-table,.system-status-sections>.section-stack>.production-visibility>.data-table{margin-inline:var(--system-status-content-inset);margin-top:var(--system-status-heading-to-content)}
  .system-status-sections>.section-stack>.system-issues>.data-table{margin-inline:var(--system-status-content-inset);margin-top:var(--system-status-heading-to-content)}
  .system-status-sections .health-status-table{width:calc(100% - (var(--system-status-content-inset) * 2))}
  .system-status-sections .health-status-table th,.system-status-sections .health-status-table td{text-align:left;overflow-wrap:anywhere}
  @media(min-width:761px){.system-status-sections .health-status-table{table-layout:fixed}.system-status-sections .health-status-table th:nth-child(1),.system-status-sections .health-status-table td:nth-child(1){width:34%}.system-status-sections .health-status-table th:nth-child(2),.system-status-sections .health-status-table td:nth-child(2){width:33%}.system-status-sections .health-status-table th:nth-child(3),.system-status-sections .health-status-table td:nth-child(3){width:33%}}
  .system-status-sections>.section-stack>.handoff-attention>.hint,.system-status-sections>.section-stack>.handoff-attention>ul{margin-inline:var(--system-status-content-inset)}
  .audit-filter{display:flex;flex-wrap:wrap;gap:8px;margin:0 0 14px}
  /* Mobile navigation: one shared panel boundary, restrained inner rows. */
  @media(max-width:760px){
   .mobile-nav{border-radius:var(--radius-md);overflow:visible}
   .mobile-nav[open]{border-radius:var(--radius-md)}
   .mobile-nav[open]>.nav-card{margin-top:0;padding:4px 6px 8px;border:0;border-radius:0;background:transparent}
   .mobile-nav .nav-chip{border-radius:var(--radius-sm)}
   .mobile-nav .nav-chip.active,.mobile-nav .nav-chip[aria-current="page"]{border-radius:var(--radius-sm)}
  }
  /* Step 4 channel names: keep the Discord prefix inside one focusable control. */
  .wizard-channel-control{display:flex;align-items:center;width:100%;min-width:0;min-height:var(--control-height-standard);border:1px solid var(--border-emphasis);border-radius:var(--control-radius);background:rgba(8,8,10,.7);color:var(--muted-2)}
  .wizard-channel-control:focus-within{border-color:rgba(255,141,72,.72);box-shadow:0 0 0 3px rgba(232,90,26,.16)}
  .wizard-channel-prefix{flex:0 0 auto;padding-left:12px;color:var(--muted-2);user-select:none}
  .wizard-plan-table .wizard-channel-control input.wizard-channel-input{flex:1 1 auto;width:100%;min-width:0;min-height:calc(var(--control-height-standard) - 2px);padding:10px 12px 10px 4px;border:0;border-radius:0;background:transparent;box-shadow:none}
  .wizard-plan-table .wizard-channel-control input.wizard-channel-input:focus{border:0;border-radius:0;box-shadow:none}
  .wizard-channel-control:has(.wizard-channel-input:disabled){opacity:.72;cursor:not-allowed}
  /* Shared telemetry geometry: attach external labels to the visible chart-box edges. */
  :root{--sparkline-chart-box-top:0px;--sparkline-chart-box-bottom:104px;--sparkline-label-safe-gap:8px}
  .api-observation-details .api-sparkline{margin-top:0}
  .api-observation-details .api-sparkline-row{margin-top:var(--sparkline-label-safe-gap)}
  .api-sparkline-y-labels{margin-top:0}
  .api-sparkline-y-label-max{top:var(--sparkline-chart-box-top);transform:none}
  .api-sparkline-y-label-min{top:calc(var(--sparkline-chart-box-bottom) - 1em);bottom:auto;transform:none}
  .system-status-sections .api-observation-card h3{font-size:16px}
  .system-status-sections .api-observation-latency strong{font-size:24px}
  .system-status-sections .api-observation-label,.system-status-sections .field-help,.system-status-sections .hint{font-size:14px}
  .system-status-sections .api-observation-meta{font-size:13px}
  .system-status-sections .api-sparkline .chart-tick,.system-status-sections .api-sparkline .chart-time-label{font-size:12px}
  .system-status-sections .api-sparkline .chart-axis-label,.system-status-sections .api-sparkline .chart-tick,.system-status-sections .api-sparkline .chart-time-label{fill:var(--muted)}
  .page-card:has(.system-status-sections)>.page-heading h1{font-size:28px}
  .page-card:has(.system-status-sections)>.page-heading h2{font-size:20px}
  .api-sparkline .chart-baseline{stroke:var(--line);stroke-width:1}
  .system-status-sections .api-sparkline .chart-tick,.system-status-sections .api-sparkline .chart-time-label{fill:#b8b5ae!important}
  .system-status-sections .api-sparkline .chart-guide,.system-status-sections .api-sparkline .chart-baseline{stroke:#56616a!important}
  .editorial-workbench .connection-resolved-endpoint{display:grid;gap:6px;margin:4px 0 16px;padding:12px 0;border-bottom:1px solid var(--divider-color)}
  .editorial-workbench .connection-resolved-endpoint-label{color:var(--muted-2);font-size:13px}
  .editorial-workbench .connection-resolved-endpoint code{font-size:15px;overflow-wrap:anywhere}
  .editorial-workbench .connection-resolved-endpoint .connection-endpoint-change{justify-self:start;min-height:34px;padding:6px 10px;font-size:13px}
  .editorial-workbench .connection-expert-network{grid-column:1 / -1;border-top:1px solid var(--divider-color);padding-top:12px}
  .editorial-workbench .connection-expert-network summary{cursor:pointer;color:var(--muted);font-size:14px}
  .editorial-workbench .connection-expert-network-content{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px 24px;padding-top:16px}
  .editorial-workbench .connection-expert-network-content .connection-form-field{min-width:0}
  @media(max-width:760px){.editorial-workbench .connection-expert-network-content{grid-template-columns:1fr}}
  /* Editorial systems refinement: one quiet workbench with explicit peer boundaries. */
  .editorial-workbench{max-width:1088px;border-radius:12px;background:var(--panel);box-shadow:none}
  .editorial-workbench>.page-heading h1{font-size:28px;line-height:1.15;font-weight:600}
  .editorial-workbench .page-heading>div>h2,.editorial-workbench .dashboard-menu>h2,.editorial-workbench .dashboard-cta>div>h2{font-size:20px;line-height:1.2;font-weight:600}
  .editorial-workbench .connections-card-header h2,.editorial-workbench .section-card>h2,.editorial-workbench .section-card>h3,.editorial-workbench .api-observation-card h3,.editorial-workbench .pipeline-health-item h3{font-size:16px;line-height:1.25;font-weight:600}
  .editorial-workbench label{font-size:14px;font-weight:500}
  .editorial-workbench .hint{font-size:14px;font-weight:400}
  .editorial-workbench .field-help{font-size:13px;font-weight:400}
  .editorial-workbench .status-pill,.editorial-workbench .status-badge,.editorial-workbench .dashboard-status-chip{font-size:12px;font-weight:600}
  .editorial-workbench .btn,.editorial-workbench .btn-sm,.editorial-workbench .btn-ghost,.editorial-workbench .btn-danger{min-height:40px;border-radius:8px}
  .editorial-workbench .dashboard-page{gap:28px}
  .editorial-workbench .dashboard-page>.dashboard-queue{border:1px solid var(--border-default);border-radius:8px;background:var(--surface-subtle);box-shadow:none}
  .editorial-workbench .dashboard-page>.dashboard-lower-grid{display:none}
  .editorial-workbench .dashboard-page>.dashboard-cta{border-radius:8px;box-shadow:none}
  .editorial-workbench .connections-edit-stack{gap:28px}
  .editorial-workbench .connections-edit-grid{gap:16px}
  .editorial-workbench .connections-edit-grid>.connections-card{border-radius:8px;background:var(--surface-subtle);box-shadow:none}
  .editorial-advanced-settings{display:grid;grid-template-columns:minmax(220px,.7fr) minmax(0,1.3fr);align-items:start;gap:16px 32px;border-top:1px solid var(--divider-color);padding-top:24px}
  .editorial-advanced-settings .editorial-advanced-heading{grid-column:1 / -1;grid-row:1}
  .editorial-advanced-settings .editorial-advanced-explanation{grid-column:1;grid-row:2}
  .editorial-advanced-settings>.connection-external-url-field{grid-column:2;grid-row:2}
  .editorial-advanced-settings>.connection-expert-network{grid-column:1 / -1;grid-row:3}
  .editorial-advanced-settings .connection-form-field{display:grid;gap:8px;max-width:none}
  .editorial-advanced-settings input{max-width:none;width:100%}
  .editorial-workbench .connections-summary-grid>.connections-card{border-radius:8px}
  .editorial-workbench .system-status-sections .system-observability-grid{gap:16px}
  .editorial-workbench .system-status-sections .system-observability-grid>article{display:grid;grid-template-rows:auto 1fr;min-height:224px;padding:16px;border:1px solid var(--border-default);border-radius:8px;background:var(--surface-subtle);box-shadow:none}
  .editorial-workbench .system-status-sections .api-sparkline{background:transparent;border-radius:0}
  .editorial-workbench .system-status-sections .pipeline-health-item{grid-template-columns:minmax(0,1fr) auto;row-gap:8px}
  .editorial-workbench .system-status-sections .pipeline-health-item>.status-badge{grid-column:2;grid-row:1}
  .editorial-workbench .connection-host-value-row{display:flex;align-items:center;gap:12px;min-width:0}
  .editorial-workbench .connection-host-value-row code{min-width:0;overflow-wrap:anywhere;color:var(--text);font-size:15px}
  .editorial-workbench .connection-host-value-row .connection-endpoint-change{flex:0 0 auto;min-height:34px;padding:6px 10px;font-size:13px}
  .editorial-workbench .connection-host-manual{display:grid;gap:8px}
  .editorial-workbench .connection-host-manual .connection-endpoint-reset{justify-self:start;min-height:34px;padding:6px 10px;font-size:13px}
  .editorial-workbench .connection-expert-network[hidden]{display:none}
  .editorial-workbench .connection-external-url-controls{display:flex;align-items:center;gap:12px;width:100%}
  .editorial-workbench .connection-external-url-controls input{flex:1 1 auto;min-width:0}
  .system-status-sections .api-observation-latency{display:flex;align-items:baseline;justify-content:space-between;gap:16px;min-width:0}
  .system-status-sections .api-observation-primary{display:flex;align-items:baseline;gap:10px;min-width:0}
  .system-status-sections .api-observation-primary .api-observation-label{white-space:nowrap}
  .system-status-sections .api-observation-latency .api-observation-meta{white-space:nowrap}
  .system-status-sections .api-observation-details .api-sparkline{margin-top:12px}
  .system-status-sections .pipeline-health-next-action{display:flex;align-items:center;gap:12px;margin:12px 0 0}
  .system-status-sections .pipeline-health-next-action p{margin:0;min-width:0}
  .system-status-sections .pipeline-health-next-action-link{flex:0 0 auto;min-height:36px;padding:7px 10px;font-size:13px}
  .editorial-workbench .audit-log-content{display:grid;gap:16px}
  .editorial-workbench .audit-log-table{border-top:1px solid var(--divider-color);padding-top:8px}
  .editorial-workbench .production-tabpanel>.section-card{border:0;border-top:1px solid var(--divider-color);border-radius:0;background:transparent;box-shadow:none;padding:20px 0 0}
  .editorial-workbench .production-context #panel-overview>.production-overview>.production-settings-section,
  .editorial-workbench .production-context #panel-notifications>.production-notifications>.production-settings-section{border:0;border-top:1px solid var(--divider-color);border-radius:0;background:transparent;box-shadow:none;padding:20px 0;margin:0}
  .editorial-workbench .production-context #panel-overview>.production-overview>.production-settings-section:first-child,
  .editorial-workbench .production-context #panel-notifications>.production-notifications>.production-settings-section:first-of-type{border-top:0;padding-top:0}
  .editorial-workbench .production-context #panel-settings>.production-settings-list{display:grid;grid-template-columns:minmax(0,1fr);gap:var(--space-1,4px);min-width:0}
  .editorial-workbench .production-context #panel-settings>.production-settings-list>.production-settings-section{border:0;border-top:1px solid var(--divider-color);border-radius:0;background:transparent;box-shadow:none;padding:20px 0;margin:0}
  .editorial-workbench .production-context #panel-settings>.production-settings-list>.production-settings-section:first-child{border-top:0;padding-top:0}
  .production-detail-surface{min-width:0;padding:14px;border:1px solid rgba(255,255,255,.08);border-radius:12px;background:rgba(255,255,255,.025)}
  .production-detail-section-title{margin:0 0 10px;font-size:1rem;line-height:1.35;font-weight:650}
  .production-detail-state-row{min-height:42px;padding:10px 12px;border:1px solid rgba(255,255,255,.07);border-radius:10px;background:rgba(255,255,255,.02);display:flex;align-items:center;color:var(--muted);line-height:1.45;overflow-wrap:anywhere}
  .production-overview{gap:10px}
  .production-overview-status .production-status-list{gap:0}
  .production-overview-status .status-row{padding:10px 8px;border-bottom:1px solid rgba(255,255,255,.07)}
  .production-overview-status .status-row:last-child{border-bottom:0}
  .production-current-issues .production-issue-list{display:grid;gap:6px;margin:0;padding:0;list-style:none}
  .production-current-issues .production-issue-row{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:12px;min-width:0;padding:9px 10px;border:1px solid rgba(255,255,255,.07);border-radius:9px;background:rgba(255,255,255,.02)}
  .production-current-issues .production-issue-row>span{min-width:0;overflow-wrap:anywhere}
  .production-current-issues .production-issue-more{padding:4px 10px;color:var(--muted-2);font-size:.82rem}
  .production-activity-section .activity-list{margin:0 0 8px}
  .production-activity-section .activity-row{padding:10px 8px;border-bottom-color:rgba(255,255,255,.07)}
  .production-activity-section .production-activity-empty{margin:0}
  .production-team-table-wrap{padding:0;border:1px solid rgba(255,255,255,.08);border-radius:12px;background:rgba(255,255,255,.025)}
  .production-team-table thead th{padding:12px 12px 10px;background:rgba(255,255,255,.035);color:var(--muted)}
  .production-team-row>th,.production-team-row>td{padding:14px 12px}
  .production-notification-heading{justify-content:flex-end;gap:10px;margin:0 0 8px}
  .production-notification-table.production-detail-surface{padding:0;overflow-x:auto}
  .production-notification-table table{border-collapse:separate;border-spacing:0}
  .production-notification-table thead th{padding:12px 12px;background:rgba(255,255,255,.045);color:var(--muted);font-size:.75rem;font-weight:650;border-bottom:1px solid var(--line)}
  .production-notification-table tbody th,.production-notification-table tbody td{padding:14px 12px;vertical-align:middle;border-bottom:1px solid rgba(255,255,255,.07)}
  .production-notification-table tbody tr:last-child th,.production-notification-table tbody tr:last-child td{border-bottom:0}
  .production-notification-row>th{font-weight:650;color:var(--text)}
  .production-wfa-chip-list{overflow:visible;white-space:normal}
  .production-wfa-effective-recipients{display:block;min-width:0;max-width:100%;overflow:hidden;white-space:nowrap}
  .production-wfa-chip-row{display:flex;align-items:center;gap:5px;min-width:0;overflow:hidden}
  .production-wfa-target-chip,.production-wfa-more-chip,.production-wfa-state-chip{display:inline-block;vertical-align:middle;min-width:0;max-width:100%;min-height:22px;padding:2px 7px;border:1px solid rgba(255,255,255,.1);border-radius:999px;background:rgba(255,255,255,.035);color:var(--text);font-size:.74rem;line-height:1.25;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .production-wfa-state-chip{color:var(--muted-2);background:rgba(255,255,255,.02)}
  .production-wfa-more-chip{flex:0 0 auto;color:var(--muted)}
  .production-routing-summary{padding:14px}
  .production-settings-list{display:grid;gap:10px}
  .production-settings-list>.production-detail-surface{padding:14px}
  .production-settings-disclosure-row{min-width:0;border:1px solid rgba(255,255,255,.08);border-radius:12px;background:rgba(255,255,255,.025);padding:0;overflow:hidden}
  .production-settings-disclosure-row>summary{min-height:52px;padding:0 14px;color:var(--text);font-size:.92rem;font-weight:650;line-height:1.35}
  .production-settings-disclosure-row[open]>summary{margin:0 0 8px;border-bottom:1px solid rgba(255,255,255,.07)}
  .production-settings-disclosure-row[open]>.detail-list,.production-settings-disclosure-row[open]>.production-diagnostics-content,.production-settings-disclosure-row[open]>.danger-zone-intro,.production-settings-disclosure-row[open]>.danger-actions,.production-settings-disclosure-row[open]>.field-help{margin:0 14px 14px}
  .production-settings-disclosure-row>.detail-list{padding-top:8px}
  .production-settings-disclosure-row .production-diagnostic-current{padding:7px 0}
  .production-settings-disclosure-row .production-diagnostic-item{padding:10px 8px;border-bottom-color:rgba(255,255,255,.07)}
  .production-settings-disclosure-row.danger-zone{border-color:rgba(255,106,80,.2);background:rgba(255,106,80,.025)}
  .production-settings-disclosure-row.danger-zone>summary{color:var(--color-status-danger)}
  .production-wfa-edit-panel{padding:14px;border-color:rgba(255,255,255,.1);background:rgba(255,255,255,.025);gap:12px}
  .production-routing-editor{padding:0;border:0;border-radius:0;background:transparent;box-shadow:none}
  .production-routing-editor [data-routing-row].selected{background:rgba(255,255,255,.045);box-shadow:inset 3px 0 0 var(--accent-2)}
  .production-routing-editor [data-routing-row].selected .routing-select-task{color:var(--text);font-weight:700}
  .production-wfa-edit-heading{padding-bottom:10px}
  .production-wfa-edit-groups{gap:16px}
  .production-wfa-edit-panel [data-wfa-automatic],.production-wfa-edit-panel [data-wfa-additional]{padding:10px 0 0;border-top:1px solid rgba(255,255,255,.07);gap:8px}
  .production-wfa-edit-panel [data-wfa-target-list] li{min-height:38px;padding:6px 0}
  .production-routing-editor-footer{margin-top:2px;padding-top:12px}
  .production-routing-editor .routing-select-task{display:inline-flex;align-items:center;max-width:100%;min-height:34px;padding:5px 8px;border:1px solid transparent;border-radius:7px;background:transparent;color:var(--text);font:inherit;text-align:start;cursor:pointer;appearance:none}
  .production-routing-editor .routing-select-task:hover{background:var(--interaction-hover)}
  .production-routing-editor .routing-select-task:focus-visible{outline:2px solid var(--interaction-focus);outline-offset:2px}
  .production-notifications>h2{display:none}
  @media(max-width:760px){.editorial-workbench .production-context .production-technical-details{grid-template-columns:minmax(0,1fr);row-gap:4px}.production-detail-surface{padding:12px}.production-current-issues .production-issue-row{grid-template-columns:minmax(0,1fr);gap:8px}.production-current-issues .production-issue-row .btn-ghost{justify-self:start}.production-notification-table.production-detail-surface{padding:0}.production-wfa-summary-line{gap:5px}.production-wfa-group{align-items:flex-start}.production-wfa-chip-row{flex-wrap:wrap}.production-settings-disclosure-row>summary{min-height:50px}.production-settings-disclosure-row[open]>.detail-list,.production-settings-disclosure-row[open]>.production-diagnostics-content,.production-settings-disclosure-row[open]>.danger-zone-intro,.production-settings-disclosure-row[open]>.danger-actions,.production-settings-disclosure-row[open]>.field-help{margin-inline:12px}.production-wfa-edit-panel{padding:12px}}
  .user-linking-lookup-error{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:var(--space-2,8px) var(--space-3,12px);padding:var(--space-3,12px);border-inline-start:2px solid var(--color-status-warning);border-radius:var(--radius-sm);background:var(--surface-subtle)}
  .user-linking-lookup-copy{min-width:0}
  .user-linking-lookup-copy>strong{display:block;color:var(--text)}
  .user-linking-lookup-copy>p{margin:3px 0 0;color:var(--muted);font-size:.84rem}
  .user-linking-lookup-error>.btn-ghost{grid-column:2;grid-row:1;white-space:nowrap}
  .user-linking-lookup-error>.advanced-details{grid-column:1/-1;margin:0}
  .editorial-workbench .user-linking-page>.section-card{border:0;border-bottom:1px solid var(--divider-color);border-radius:0;background:transparent;box-shadow:none}
  .editorial-workbench .user-linking-page>.user-linking-server-select,.editorial-workbench .user-linking-page>.user-linking-directory{border-bottom:0}
  .editorial-workbench .user-linking-select-hint{margin:10px 0 0;color:var(--muted-2);font-size:13px}
   .system-status-sections .api-observation-latency{display:flex;align-items:baseline;justify-content:space-between;gap:16px;min-width:0}
   .system-status-sections .api-observation-primary{display:flex;align-items:baseline;gap:9px;min-width:0}
   .system-status-sections .api-observation-primary strong{font-size:24px;line-height:1.15;font-variant-numeric:tabular-nums}
   .system-status-sections .api-observation-latency .api-observation-meta{margin-left:auto;color:var(--muted-2);font-size:13px;white-space:nowrap}
   .system-status-sections .api-sparkline .telemetry-line{fill:none;stroke:#8ecf8b;stroke-width:2;stroke-linecap:round;stroke-linejoin:round}
   .system-status-sections .api-sparkline .telemetry-point.success{fill:#8ecf8b;stroke:var(--surface);stroke-width:1}
   .system-status-sections .api-sparkline .telemetry-point:focus{outline:none;filter:drop-shadow(0 0 2px #fff)}
   .system-status-sections .pipeline-health-item{grid-template-columns:minmax(0,1fr) auto;grid-template-areas:"copy rail";align-items:start;gap:8px 16px}
   .system-status-sections .pipeline-health-copy{grid-area:copy;min-width:0}
   .system-status-sections .pipeline-health-rail{grid-area:rail;display:flex;flex-direction:row;align-items:center;justify-content:flex-end;gap:8px;min-width:0}
   .system-status-sections .pipeline-health-rail .status-badge{white-space:nowrap}
   .system-status-sections .pipeline-health-rail .pipeline-health-action{margin:0;text-align:right}
   .system-status-sections .pipeline-health-diagnostic{margin-block-start:8px;margin-inline-start:1em;width:max-content;max-width:calc(100% - 1em);color:var(--muted-2);font-size:12px}
   .system-status-sections .pipeline-health-diagnostic summary{cursor:pointer;list-style:disclosure-closed;line-height:1.4;padding-inline-start:0}
   .system-status-sections .pipeline-health-diagnostic[open] summary{margin-bottom:6px}
   .system-status-sections .pipeline-health-diagnostic-content{max-width:100%;margin-inline-start:1em;overflow-x:auto}
   .system-status-sections .pipeline-detail-list{display:grid;gap:4px;margin:0;color:var(--muted);font-size:12px}
   .system-status-sections .pipeline-detail-list>div{display:grid;grid-template-columns:minmax(110px,auto) minmax(0,1fr);gap:8px}
   .system-status-sections .pipeline-detail-list dt{color:var(--muted-2)}
   .system-status-sections .pipeline-detail-list dd{margin:0;overflow-wrap:anywhere}
   .system-status-sections .pipeline-health-next-action{display:none}
  .setup-required-state{display:grid;gap:24px;max-width:640px}
  .setup-required-message{margin:0;color:var(--muted);font-size:14px}
  .editorial-workbench .connections-footer{margin-top:24px}
  @media(max-width:760px){.editorial-workbench>.page-heading h1{font-size:28px}.editorial-workbench .connections-edit-stack{gap:24px}.editorial-advanced-settings{grid-template-columns:1fr;padding-top:20px}.editorial-advanced-settings .editorial-advanced-heading,.editorial-advanced-settings .editorial-advanced-explanation,.editorial-advanced-settings>.connection-external-url-field,.editorial-advanced-settings>.connection-expert-network{grid-column:1;grid-row:auto}.editorial-workbench .connection-external-url-controls{align-items:stretch;flex-wrap:wrap}.editorial-workbench .connection-external-url-controls input{flex-basis:100%}.editorial-workbench .connection-external-url-controls .btn-ghost{margin-left:auto}.system-status-sections .api-observation-latency{align-items:baseline;flex-direction:row;gap:8px}.system-status-sections .api-observation-primary{flex-wrap:wrap}.system-status-sections .api-observation-latency .api-observation-meta{white-space:normal;text-align:right}.system-status-sections .pipeline-health-item{grid-template-columns:minmax(0,1fr);grid-template-areas:"copy" "rail";align-items:start}.system-status-sections .pipeline-health-rail{flex-direction:row;align-items:center;justify-content:flex-end;flex-wrap:wrap;min-width:0}.system-status-sections .pipeline-health-rail .pipeline-health-action{white-space:normal;text-align:right}}
  /* Production Detail shares Current IA section and row grammar; avoid nested white frames. */
  .editorial-workbench .production-context .production-detail-surface{min-width:0;padding:0;border:0;border-radius:0;background:transparent;box-shadow:none}
  .editorial-workbench .production-context #panel-overview>.production-overview>.production-settings-section{margin:0;padding:20px 0;border:0;border-top:1px solid var(--divider-color);border-radius:0;background:transparent;box-shadow:none}
  .editorial-workbench .production-context #panel-settings>.production-settings-list>.production-settings-section{margin:0;padding:0;border:0;border-top:1px solid var(--divider-color);border-radius:0;background:transparent;box-shadow:none}
  .editorial-workbench .production-context #panel-overview>.production-overview>.production-settings-section:first-child,
  .editorial-workbench .production-context #panel-settings>.production-settings-list>.production-settings-section:first-child{border-top:0;padding-top:0}
  .editorial-workbench .production-context #panel-overview>.production-overview{gap:0}
  .editorial-workbench .production-context .production-detail-section-title{margin:0 0 10px;font-size:1rem;line-height:1.35;font-weight:650}
  .editorial-workbench .production-context .production-detail-state-row{min-height:42px;padding:10px 12px;border:0;border-left:2px solid var(--line);border-radius:0;background:var(--surface-subtle);color:var(--muted)}
  .editorial-workbench .production-context .production-overview-status .status-row{padding:12px 0;border-bottom:1px solid var(--divider-color)}
  .editorial-workbench .production-context .production-overview-status .status-row:last-child{border-bottom:0}
  .editorial-workbench .production-context .production-issue-list{display:grid;gap:0;margin:0;padding:0;list-style:none}
  .editorial-workbench .production-context .production-issue-row{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:12px;min-width:0;padding:12px 0;border:0;border-top:1px solid var(--divider-color);border-radius:0;background:transparent}
  .editorial-workbench .production-context .production-issue-row>span{min-width:0;overflow-wrap:anywhere}
  .editorial-workbench .production-context .production-activity-section .activity-row{padding:12px 0;border-bottom-color:var(--divider-color)}
  .editorial-workbench .production-context .production-team-table-wrap{padding:0;border:0;border-radius:0;background:transparent}
  .editorial-workbench .production-context .production-team-table thead th{padding:0 10px 10px;background:transparent;color:var(--muted)}
  .editorial-workbench .production-context .production-team-status-inline{display:flex;align-items:center;gap:6px 8px;flex-wrap:wrap}.production-team-status-inline>*{flex:0 0 auto;white-space:nowrap}.production-team-status-actions{flex-direction:row;align-items:center;flex-wrap:wrap;column-gap:var(--space-2,8px);row-gap:var(--space-1,4px)}
  .editorial-workbench .production-context .production-team-status-actions .status-pill{flex:0 0 auto}
  .editorial-workbench .production-context .production-team-row>th,.editorial-workbench .production-context .production-team-row>td{padding:14px 10px}
  .editorial-workbench .production-context .production-notification-table{padding:0;overflow:visible}
  .editorial-workbench .production-context .production-notification-table table{width:100%;min-width:0;border-collapse:collapse;border-spacing:0;table-layout:fixed}
  .editorial-workbench .production-context .production-notification-table thead th{padding:0 10px 10px;background:transparent;color:var(--muted);border-bottom:1px solid var(--divider-color)}
  .editorial-workbench .production-context .production-notification-table tbody th,.editorial-workbench .production-context .production-notification-table tbody td{padding:14px 10px;border-bottom:1px solid var(--divider-color)}
  .editorial-workbench .production-context .production-settings-list{display:grid;grid-template-columns:minmax(0,1fr);gap:var(--space-1,4px);min-width:0}
  .editorial-workbench .production-context .production-settings-disclosure-row{min-width:0;padding:0;border:0;border-top:1px solid var(--divider-color);border-radius:0;background:transparent;box-shadow:none;overflow:visible}
  .editorial-workbench .production-context .production-settings-disclosure-row>summary{min-height:var(--control-height-dense,38px);padding:0 var(--space-2,8px);color:var(--text);font-size:.92rem;font-weight:650;display:flex;align-items:center;gap:8px;cursor:pointer;list-style:none}
  .editorial-workbench .production-context .production-settings-disclosure-row>summary::-webkit-details-marker{display:none}
  .editorial-workbench .production-context .production-settings-disclosure-row>summary::before{content:"›";display:inline-block;width:10px;color:var(--muted-2);font-size:1.2rem;line-height:1}
  .editorial-workbench .production-context .production-settings-disclosure-row[open]>summary::before{transform:rotate(90deg)}
  .editorial-workbench .production-context .production-settings-disclosure-row[open]>summary{margin:0 0 var(--space-1,4px);border-bottom:1px solid var(--divider-color)}
  .editorial-workbench .production-context .production-settings-disclosure-row[open]>.detail-list,.editorial-workbench .production-context .production-settings-disclosure-row[open]>.production-diagnostics-content,.editorial-workbench .production-context .production-settings-disclosure-row[open]>.danger-zone-intro,.editorial-workbench .production-context .production-settings-disclosure-row[open]>.danger-actions,.editorial-workbench .production-context .production-settings-disclosure-row[open]>.field-help{margin:0 var(--space-2,8px) var(--space-2,8px)}
  .editorial-workbench .production-context .production-settings-disclosure-row.danger-zone{border-top-color:rgba(255,106,80,.32);background:transparent}
  .editorial-workbench .production-context .production-settings-disclosure-row.danger-zone>summary{color:var(--color-status-danger)}
  .editorial-workbench .production-context .production-routing-editor [data-routing-row].selected{box-shadow:none}
   .editorial-workbench .production-context .production-wfa-edit-panel{display:grid;gap:var(--space-4,16px);padding:var(--space-4,16px) 18px;border:0;border-top:1px solid var(--divider-color);border-radius:0;background:var(--surface-subtle);box-shadow:none}
  .editorial-workbench .production-context .production-wfa-edit-panel .production-wfa-edit-heading{padding-bottom:0;border-bottom:0}
  .editorial-workbench .production-context .production-wfa-edit-panel [data-wfa-automatic]{border-block:0}
  .editorial-workbench .production-context dialog,.editorial-workbench .production-team-page dialog{color-scheme:dark;border-color:var(--border-default);border-radius:var(--radius-md);background:var(--surface-overlay);color:var(--text)}
  .editorial-workbench .production-context dialog select,.editorial-workbench .production-team-page dialog select{color-scheme:dark;background:var(--surface-control);color:var(--text);border-color:var(--border-default)}
  .production-context .production-notification-heading{display:flex;justify-content:flex-end;margin:0 0 var(--space-3,12px)}
  .production-context .production-notification-actions{display:flex;align-items:center;gap:var(--space-2,8px);min-height:32px}
  .production-context .production-routing-editor .routing-select-task{display:inline-flex;align-items:center;gap:var(--space-2,8px);width:100%;min-width:0;padding:6px 8px;border:0;border-radius:var(--radius-sm);background:transparent;color:var(--color-content);text-align:left;cursor:pointer}
  .production-context .production-routing-editor .routing-task-type-name{min-width:0;overflow-wrap:anywhere}
  .production-context .production-routing-editor .routing-select-task:hover{background:var(--surface-subtle)}
  .production-context .production-routing-editor .routing-select-task[aria-pressed=true]{color:var(--text);font-weight:650;background:transparent}
  .production-context .production-routing-editor .routing-expand-indicator{width:7px;height:7px;flex:0 0 7px;margin-inline-start:auto;border-right:1px solid var(--color-content-subtle);border-bottom:1px solid var(--color-content-subtle);transform:rotate(45deg);transition:transform .14s ease}
  .production-context .production-routing-editor .routing-select-task[aria-expanded=true] .routing-expand-indicator{transform:rotate(225deg)}
  .production-context .production-routing-editor{gap:var(--space-4,16px)}
  .production-context .production-routing-editor [data-current-routing-form]{display:grid;row-gap:var(--space-4,16px);min-width:0}
  .production-context .production-routing-editor .production-routing-editor-actions{margin:0}
  .production-context .production-routing-editor .production-routing-editor-footer{margin:0;padding-top:var(--space-4,16px)}
  .production-context .production-routing-editor [data-apply-message]:empty{display:none}
  .production-context .production-routing-editor [data-apply-message]:not(:empty){padding:var(--space-2,8px) var(--space-3,12px);border-inline-start:2px solid var(--accent-2);background:var(--surface-subtle);color:var(--muted)}
  .production-context .production-wfa-edit-groups{grid-template-columns:minmax(0,1fr);gap:var(--space-4,16px)}
  .production-context .production-settings-list{display:grid;gap:var(--space-1,4px);}
  .production-context .production-wfa-channel{gap:var(--space-2,8px);}
  .production-context .production-wfa-new-channel{display:grid;gap:var(--space-1,4px);margin:0;color:var(--muted-2);font-size:.82rem}
  .production-context .production-wfa-new-channel input{width:100%;min-width:0}
  .production-context .production-wfa-edit-panel .production-wfa-edit-heading{padding:var(--space-3,12px) 0;border-bottom:0}
  .production-context .production-wfa-edit-panel [data-wfa-automatic]{padding:var(--space-2,8px) 0;border-block:0}
  .production-context .production-wfa-edit-panel [data-wfa-additional]{padding:var(--space-2,8px) 0;border:0}
  .production-context .production-wfa-edit-panel .production-wfa-add-target{min-height:var(--control-height-dense,38px);width:auto;justify-self:start}
  .production-context .production-routing-editor .routing-list-scroll{max-height:min(58vh,540px);overflow-y:auto;overflow-x:hidden;overscroll-behavior:contain;scrollbar-gutter:stable}
  .production-context .production-routing-editor .wizard-plan-table{overflow:visible}
  .production-context .production-routing-editor .wizard-plan-table table{width:100%;min-width:0;table-layout:fixed}
  .production-context .production-routing-editor .wizard-plan-table th:first-child,.production-context .production-routing-editor .wizard-plan-table td:first-child{width:34%}
  .production-context .production-routing-editor .wizard-plan-table th:nth-child(2),.production-context .production-routing-editor .wizard-plan-table td:nth-child(2){width:58%}
  .production-context .production-routing-editor .wizard-plan-table th:last-child,.production-context .production-routing-editor .wizard-plan-table td:last-child{width:8%;text-align:right}
  .production-context .production-routing-editor .wizard-plan-table td{padding:8px 6px;vertical-align:middle}
  .production-context .production-routing-editor .routing-select-task{min-height:38px;padding-inline:4px}
  .production-context .production-routing-editor [data-routing-row][tabindex="0"]:focus-visible{outline:2px solid var(--interaction-focus);outline-offset:-2px}
  .production-context .production-routing-editor .routing-new-task-type,.production-context .production-routing-editor .routing-destination-control{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);align-items:center;gap:8px;min-width:0}
  .production-context .production-routing-editor [data-task-selector-wrap][hidden],.production-context .production-routing-editor [data-custom-channel-field][hidden]{display:none!important}
  .production-context .production-routing-editor [data-select-task][hidden]{display:none!important}
  .production-context .production-routing-editor .routing-new-task-type{display:block;position:relative}
  .production-context .production-routing-editor .routing-task-type-listbox{z-index:1120}
  .production-context .production-routing-editor [data-task-type-select],.production-context .production-routing-editor [data-destination-control]{width:100%;min-width:0;min-height:var(--control-height-dense,38px);padding-inline:8px;color-scheme:dark;background:var(--surface-control);color:var(--text);border:1px solid var(--border-default);border-radius:var(--radius-sm)}
  .production-context .production-routing-editor [data-new-channel-name]{width:100%;min-width:0;min-height:var(--control-height-dense,38px)}
  .production-context .production-routing-editor [data-routing-row].selected>td{background:transparent;border-bottom-color:var(--divider-color)}
  .production-context .production-routing-editor [data-routing-row].selected>td:first-child{box-shadow:none}
  .production-context .production-routing-editor [data-routing-row] [data-select-task]:focus-visible,.production-context .production-routing-editor [data-routing-row] select:focus-visible{outline:2px solid var(--accent-2);outline-offset:1px}
  .production-context .production-routing-editor [data-editor-parking]{min-width:0}
  .production-context .production-routing-editor .production-routing-wfa-detail{min-width:0}
  .production-context .production-routing-editor .production-wfa-edit-panel[hidden]{display:none}
  .production-context .production-routing-editor .production-wfa-edit-heading{display:flex;align-items:baseline;justify-content:space-between;gap:12px}
  .production-context .production-routing-editor .production-wfa-edit-heading>span{color:var(--muted-2);font-size:.8rem}
  .production-context .production-routing-editor .production-wfa-recipient-row{grid-template-columns:minmax(110px,20%) minmax(0,1fr) auto;min-height:42px;padding:8px 0}
  .production-context .production-routing-editor-footer{position:relative}
  @media(max-width:760px){.production-context .production-routing-editor .routing-list-scroll{max-height:58vh}.production-context .production-routing-editor .routing-list-scroll>.wizard-plan-table{margin:0}.production-context .production-routing-editor .wizard-plan-table table,.production-context .production-routing-editor .wizard-plan-table tbody{display:block;width:100%;min-width:0}.production-context .production-routing-editor .wizard-plan-table thead{position:absolute;width:1px;height:1px;margin:-1px;padding:0;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}.production-context .production-routing-editor .wizard-plan-table tr[data-routing-row]{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1.2fr) auto;gap:5px;padding:6px 0;border-top:1px solid var(--divider-color)}.production-context .production-routing-editor .wizard-plan-table td{display:block;width:auto!important;min-width:0;padding:4px!important;border:0}.production-context .production-routing-editor .wizard-plan-table td:nth-child(2){display:block!important}.production-context .production-routing-editor .routing-new-task-type,.production-context .production-routing-editor .routing-destination-control{grid-template-columns:minmax(0,1fr)}.production-context .production-routing-editor .routing-row-menu summary{width:30px;height:30px}.production-context .production-routing-editor .production-wfa-recipient-row{grid-template-columns:minmax(0,1fr) auto;gap:8px}.production-context .production-routing-editor .production-wfa-recipient-row [data-wfa-target-list]{grid-column:1/-1}.production-context .production-routing-editor .production-wfa-add-target{grid-column:1/-1;justify-self:start}}
  @media(max-width:430px){.production-context .production-routing-editor .wizard-plan-table tr[data-routing-row]{grid-template-columns:minmax(0,1fr) auto;gap:6px}.production-context .production-routing-editor .wizard-plan-table td:first-child{grid-column:1/-1}.production-context .production-routing-editor .wizard-plan-table td:nth-child(2){grid-column:1}.production-context .production-routing-editor .wizard-plan-table td:last-child{grid-column:2;grid-row:2}.production-context .production-routing-editor .routing-destination-control{grid-template-columns:minmax(0,1fr) minmax(0,1fr)}.production-context .production-routing-editor .routing-destination-select{font-size:.82rem}.production-context .production-routing-editor .production-wfa-edit-heading{align-items:flex-start;flex-direction:column;gap:4px}}
  .production-context .production-settings-disclosure-row .production-diagnostic-item{padding:var(--space-2,8px) 0}
  .production-context .production-unconfigured{display:grid;gap:var(--space-section,24px)}
  .production-context .production-unconfigured-state{display:grid;grid-template-columns:minmax(0,1fr);align-items:start;gap:var(--space-3,12px);padding:var(--space-4,16px) 0 0;border:0;border-top:1px solid var(--divider-color);background:transparent}
  .production-context .production-unconfigured-content{display:grid;grid-template-columns:minmax(0,1fr);gap:var(--space-2,8px);min-width:0}
  .production-context .production-unconfigured-actions{grid-column:1;grid-row:auto;align-items:center;justify-content:flex-start;flex-wrap:wrap;gap:var(--space-2,8px);margin:0;white-space:normal}
  .production-context .production-unconfigured-state h2,.production-context .production-unconfigured-state p{margin:0}
  .production-context .production-storage-form{display:grid;grid-template-columns:minmax(0,1fr);gap:var(--space-2,8px)}
  .production-context .production-storage-field{margin:0;color:var(--muted-2)}
  .production-context .production-storage-control-row{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:var(--space-2,8px);min-width:0}
  .production-context .production-storage-control-row input{box-sizing:border-box;width:100%;max-width:none;min-width:0;height:var(--control-height-standard,44px)}
  .production-context .production-storage-actions{align-items:center;margin:0;white-space:nowrap}
  .production-context .production-storage-actions .btn{min-width:88px;height:var(--control-height-standard,44px)}
  .production-context .production-routing-editor .wizard-plan-table{overflow:visible}
  .production-context .routing-row-menu summary{position:relative;z-index:1101}
  .production-context .routing-row-menu[open] summary{background:var(--surface-subtle);box-shadow:none}
  .production-context .routing-row-menu-panel{position:absolute;z-index:1100;right:0;top:calc(100% + var(--space-1,4px));min-width:200px;max-width:min(280px,calc(100vw - 16px));max-height:none;overflow:visible;border-color:rgba(255,141,72,.35);background:var(--surface-overlay);box-shadow:0 16px 36px rgba(0,0,0,.48)}
  .production-context dialog select option{background:var(--surface-overlay);color:var(--text)}
  .production-context dialog select option:disabled{color:var(--muted);background:var(--surface-subtle)}
  .production-context dialog .button-row,.production-routing-editor dialog .button-row{align-items:center;gap:var(--space-2,8px);margin-top:var(--space-3,12px)}.production-context dialog .button-row>*,.production-routing-editor dialog .button-row>*{min-height:40px}
  .production-context dialog[data-wfa-add-modal] .button-row,.production-routing-editor dialog[data-wfa-add-modal] .button-row{display:flex;flex-direction:row;flex-wrap:nowrap;justify-content:flex-end}
  .production-context dialog[data-wfa-add-modal]{overflow:visible}
  .production-context dialog [data-wfa-add-cancel]{background:var(--surface-control);border-color:var(--border-default);color:var(--text)}
  .production-context dialog [data-wfa-add-confirm]{margin-inline-start:auto}
  .production-context dialog :focus-visible{outline:2px solid var(--interaction-focus);outline-offset:2px}
  .production-context .recipient-picker-label{display:grid;gap:var(--space-1,4px);margin:12px 0;color:var(--muted-2)}
  .production-context .recipient-picker{position:relative;display:grid;min-width:0}
  .production-context .recipient-combobox{box-sizing:border-box;display:flex;align-items:center;justify-content:space-between;gap:12px;width:100%;min-height:var(--control-height-dense,38px);padding:0 12px;border:1px solid var(--border-default);border-radius:var(--radius-sm);background:var(--surface-control);color:var(--text);text-align:left;cursor:pointer}
  .production-context .recipient-combobox-indicator{flex:0 0 auto;color:var(--muted-2)}
  .production-context .routing-task-type-combobox{min-height:var(--control-height-dense,38px)}
  .recipient-listbox{position:fixed;z-index:1110;display:grid;width:min(100%,420px);max-height:min(220px,40vh);overflow-y:auto;padding:4px;border:1px solid var(--border-default);border-radius:var(--radius-sm);background:var(--bg2);color:var(--text);box-shadow:0 12px 28px rgba(0,0,0,.42)}
  .recipient-listbox[hidden]{display:none}
  .recipient-listbox>[role="option"]{display:block;width:100%;min-height:36px;padding:8px 10px;border:0;border-radius:4px;background:transparent;color:var(--text);text-align:left;font:inherit;cursor:pointer}
  .recipient-listbox>[role="option"]:hover,.recipient-listbox>[role="option"]:focus-visible{background:var(--interaction-hover);outline:none}
  .recipient-listbox>[role="option"][aria-disabled="true"],.recipient-listbox .recipient-option-disabled{display:block;min-height:36px;padding:8px 10px;color:var(--muted-2);background:var(--surface-subtle);cursor:not-allowed}
  @media(max-width:760px){
    .editorial-workbench .production-context .production-storage-control-row{grid-template-columns:minmax(0,1fr)}
    .editorial-workbench .production-context .production-storage-actions{justify-self:end}
    .editorial-workbench .production-context .production-unconfigured-state{grid-template-columns:minmax(0,1fr);align-items:start;gap:var(--space-3,12px)}
    .editorial-workbench .production-context .production-unconfigured-actions{grid-column:1;grid-row:auto;justify-content:flex-start;flex-wrap:wrap;white-space:normal}
    .editorial-workbench .production-context #panel-overview>.production-overview>.production-settings-section{padding:20px 0}
    .editorial-workbench .production-context #panel-settings>.production-settings-list>.production-settings-section{padding:var(--space-1,4px) 0}
    .editorial-workbench .production-context .production-current-issues .production-issue-row{grid-template-columns:minmax(0,1fr);gap:8px}
    .editorial-workbench .production-context .production-notification-table table,.editorial-workbench .production-context .production-notification-table tbody{display:block;width:100%;min-width:0}
    .editorial-workbench .production-context .production-notification-table thead{position:absolute;width:1px;height:1px;margin:-1px;padding:0;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}
    .editorial-workbench .production-context .production-notification-row{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:8px 12px;padding:12px 0;border-bottom:1px solid var(--divider-color)}
    .editorial-workbench .production-context .production-notification-row>th{grid-column:1/-1;padding:0 0 4px;border:0}
    .editorial-workbench .production-context .production-notification-row>td{display:block;min-width:0;padding:0;border:0;overflow-wrap:anywhere}
    .editorial-workbench .production-context .production-notification-row>td[data-label]::before{display:block;margin-bottom:4px;content:attr(data-label);color:var(--muted-2);font-size:.72rem}
    .editorial-workbench .production-context .production-wfa-summary-line{grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:5px}
    .editorial-workbench .production-context .production-wfa-group{align-items:center;gap:4px;min-width:0}
    .editorial-workbench .production-context .production-wfa-kind{padding-inline:5px;font-size:.65rem}
    .editorial-workbench .production-context .production-wfa-value{font-size:.76rem}
    .editorial-workbench .production-context .production-settings-disclosure-row>summary{min-height:var(--control-height-dense,38px)}
    .editorial-workbench .production-context .production-wfa-edit-panel{gap:12px;padding:12px}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table{overflow:visible}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table table,.editorial-workbench .production-context .production-routing-editor .wizard-plan-table tbody{display:block;width:100%;min-width:0}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table thead{position:absolute;width:1px;height:1px;margin:-1px;padding:0;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-row]{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:6px 10px;padding:10px 0;border-bottom:1px solid var(--divider-color)}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-row]>td{display:block;min-width:0;padding:0;border:0}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-row]>td:first-child{grid-column:1;grid-row:1}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-row]>td:nth-child(2){grid-column:1/-1;grid-row:2}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-row]>td:nth-child(3){grid-column:2;grid-row:1}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-row] .routing-select-task{white-space:normal;text-align:left}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-row] select{width:100%;min-width:0}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-route-editor],.editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-new-editor]{display:block;width:100%;padding:0;border:0}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-route-editor][hidden],.editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-new-editor][hidden],.editorial-workbench .production-context .production-routing-editor .wizard-plan-table [hidden]{display:none!important}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-route-editor]>td,.editorial-workbench .production-context .production-routing-editor .wizard-plan-table [data-routing-new-editor]>td{display:block;width:100%;padding:0;border:0}
    .editorial-workbench .production-context .production-routing-editor .wizard-plan-table .production-wfa-edit-panel{margin:6px 0 12px;padding:12px}
    .editorial-workbench .production-context .production-wfa-recipient-row{grid-template-columns:76px minmax(0,1fr);gap:8px;padding:9px 0}
    .editorial-workbench .production-context .production-wfa-recipient-row [data-wfa-add-target]{grid-column:2;justify-self:start}
    .editorial-workbench .production-context .production-wfa-recipient-row .field-help{grid-column:2}
    .editorial-workbench .production-context .production-routing-editor-footer{gap:8px}
    .production-context .production-storage-control-row{grid-template-columns:minmax(0,1fr);align-items:stretch}
    .production-context .production-storage-actions{justify-content:flex-end}
  }
  @media(max-width:520px){.user-linking-lookup-error{grid-template-columns:minmax(0,1fr)}.user-linking-lookup-error>.btn-ghost{grid-column:1;grid-row:auto;justify-self:start}.user-linking-lookup-error>.advanced-details{grid-column:1}}
  .editorial-workbench .production-context .production-wfa-edit-panel [data-wfa-automatic]{border:0;padding:var(--space-2,8px) 0}
  .editorial-workbench .production-context .production-wfa-edit-panel [data-wfa-additional]{border:0;border-top:1px solid var(--divider-color);margin-top:var(--space-1,4px);padding:var(--space-3,12px) 0 var(--space-1,4px)}
  /* Narrow widths: tables that cannot shrink turn each row into a labeled card. */
  @media(max-width:760px){
    .mobile-card-table,.mobile-card-table tbody{display:block;width:100%;min-width:0}
    .mobile-card-table thead{position:absolute;width:1px;height:1px;margin:-1px;padding:0;overflow:hidden;clip:rect(0,0,0,0);white-space:nowrap;border:0}
    .mobile-card-table tr{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px 14px;padding:14px 0;border-top:1px solid var(--divider-color)}
    .mobile-card-table tr:first-child{border-top:0;padding-top:0}
    .mobile-card-table tr>th,.mobile-card-table tr>td{display:grid;grid-template-columns:minmax(0,1fr);gap:4px;min-width:0;padding:0;border:0;overflow-wrap:anywhere}
    .mobile-card-table tr>.mobile-card-lead{grid-column:1/-1}
    .mobile-card-table tr>.mobile-card-lead:has(.status-pill){grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:10px}
    .mobile-card-table tr>[data-label]::before,.mobile-card-table tr>.mobile-card-lead-label::before{content:attr(data-label);color:var(--muted-2);font-size:.74rem;letter-spacing:.02em}
  }
  /* ===== Admin UI design system v1: docs/agent/plans/active/admin-ui-design-system.md ===== */
  :root{--ds-btn-h:40px;--ds-btn-h-compact:32px;--ds-pill-h:24px;--ds-disabled-fg:#9a958d}
  /* 1. Buttons: one regular size (40px) and one compact size (32px, rows only). */
  .editorial-workbench .btn,.editorial-workbench .btn-sm,.editorial-workbench .btn-ghost,.editorial-workbench .btn-danger,.editorial-workbench .btn-quiet{box-sizing:border-box;display:inline-flex;align-items:center;justify-content:center;gap:var(--space-2);min-height:var(--ds-btn-h);min-width:80px;padding:0 var(--space-4);border-radius:8px;font-size:14px;font-weight:600;letter-spacing:.02em;line-height:1.2;white-space:nowrap;text-decoration:none}
  .editorial-workbench .btn-quiet{border:1px solid transparent;background:transparent;color:var(--accent-2);box-shadow:none;cursor:pointer}
  .editorial-workbench .btn-quiet:hover{background:var(--interaction-hover);color:var(--text)}
  .editorial-workbench td .btn,.editorial-workbench td .btn-ghost,.editorial-workbench td .btn-danger,.editorial-workbench td .btn-quiet,.editorial-workbench li .btn-ghost,.editorial-workbench li .btn-danger,.editorial-workbench .production-wfa-recipient-row .btn-ghost{min-height:var(--ds-btn-h-compact);min-width:64px;padding:0 var(--space-3);font-size:13px}
  .editorial-workbench .btn:disabled,.editorial-workbench .btn-ghost:disabled,.editorial-workbench .btn-danger:disabled,.editorial-workbench .btn-quiet:disabled{opacity:1;color:var(--ds-disabled-fg);background:rgba(255,255,255,.05);border:1px solid rgba(255,255,255,.12);box-shadow:none;cursor:not-allowed}
  .editorial-workbench .button-row,.editorial-workbench .inline-actions{gap:var(--space-2)}
  /* 2. Pills: one size for every status marker. */
  .editorial-workbench .status-pill,.editorial-workbench .status-badge,.editorial-workbench .dashboard-status-chip{box-sizing:border-box;display:inline-flex;align-items:center;justify-content:center;gap:var(--space-1);width:auto;min-width:0;height:auto;min-height:var(--ds-pill-h);padding:0 10px;border-radius:999px;font-size:12px;font-weight:600;line-height:1.2;white-space:nowrap}
  /* 3. Tables: identity column keeps its width, action column is content-sized, rows never grow from wrapping names. */
  .editorial-workbench table th,.editorial-workbench table td{padding:12px}
  .editorial-workbench .production-notification-row>th,.editorial-workbench .production-team-member strong,.editorial-workbench .user-link-grid-row>td:first-child{overflow-wrap:normal;word-break:normal}
  .table-wrap:has(.user-link-grid-row) table{grid-template-columns:minmax(14rem,1.4fr) minmax(10rem,1fr) minmax(0,1.7fr) max-content}
  .editorial-workbench .production-team-table{table-layout:fixed}
  .production-team-col-member{width:20%}.production-team-col-role{width:11%}.production-team-col-position{width:17%}.production-team-col-discord{width:22%}.production-team-col-status{width:10rem}.production-team-col-actions{width:14rem}
  .editorial-workbench .production-team-discord,.editorial-workbench .production-team-member strong,.editorial-workbench .production-team-discord-name,.editorial-workbench .user-link-discord-identity{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .editorial-workbench .production-team-actions .production-team-status-inline{display:flex;align-items:center;gap:6px 8px;flex-wrap:wrap}.production-team-status-inline>*{flex:0 0 auto;white-space:nowrap}.production-team-status-actions{flex-wrap:wrap;justify-content:flex-start;gap:var(--space-1) var(--space-2)}
  .editorial-workbench .production-team-status{vertical-align:middle}
  /* 4. Section header: title left, status + action right, one row. */
  .production-context .production-notification-heading{justify-content:space-between;align-items:center;gap:var(--space-3);margin:0 0 var(--space-4)}
  .production-context .production-notification-heading h3,.production-context .production-routing-editor>.page-heading h3{margin:0;font-size:1rem}
  .production-context .production-notification-actions{min-height:0;gap:var(--space-2)}
  .production-context .production-routing-editor>.page-heading{align-items:center;margin:0}
  /* 5. Edit pattern: disclosure marker leads the task name; label column is fixed next to the value. */
  .production-context .production-routing-editor .routing-select-task{justify-content:flex-start}
  .production-context .production-routing-editor .routing-expand-indicator{margin-inline-start:0;margin-inline-end:var(--space-2)}
  .production-context .production-routing-editor .production-wfa-recipient-row{grid-template-columns:9rem minmax(0,1fr) auto;align-items:center;gap:var(--space-3)}
  .production-context .production-routing-editor .production-wfa-recipient-row .production-wfa-recipient-kind{color:var(--muted-2)}
  .production-context .production-routing-editor-actions{display:flex;align-items:center;justify-content:flex-end;gap:var(--space-2);margin:0;padding-top:var(--space-4);border-top:1px solid var(--divider-color)}
  .production-context .production-routing-editor-actions [data-pending-status]{margin-inline-end:auto;color:var(--muted);font-size:13px}
  .production-context .production-routing-editor-actions .btn-ghost{order:1}.production-context .production-routing-editor-actions .btn{order:2}
  /* 6. Production list row: name, fixed state column, action button. */
  .production-list-item{align-items:center;gap:var(--space-4)}
  @media(min-width:761px){.production-list-item{grid-template-columns:minmax(0,1fr) 8rem auto}.production-list-item>*{grid-row:1}.production-list-item>:nth-child(1){grid-column:1}.production-list-item>:nth-child(2){grid-column:2}.production-list-item>:nth-child(3){grid-column:3}}
  @media(max-width:760px){.production-list-item{grid-template-columns:minmax(0,1fr) auto;gap:var(--space-3)}.production-list-item>:nth-child(1){grid-column:1/-1;grid-row:1}.production-list-item>:nth-child(2){grid-column:1;grid-row:2}.production-list-item>:nth-child(3){grid-column:2;grid-row:2}}
  .production-list-item .production-list-link{text-decoration:none}
  .production-list-item .production-list-open{color:inherit}
  /* 7. Dialogs: fixed width, 16px rhythm, right-aligned action bar. */
  .editorial-workbench dialog{box-sizing:border-box;width:min(560px,calc(100vw - 32px));max-width:none;padding:var(--space-5)}
  .editorial-workbench dialog h3,.editorial-workbench dialog h4{margin:0 0 var(--space-4);font-size:18px;font-weight:600}
  .editorial-workbench dialog .button-row{margin-top:var(--space-5);justify-content:flex-end;gap:var(--space-2)}
  .editorial-workbench dialog [data-wfa-add-confirm]{margin-inline-start:0}
  .editorial-workbench dialog .recipient-picker-label{margin:var(--space-4) 0 0}
  .editorial-workbench dialog .recipient-mode-tabs{margin-bottom:var(--space-4)}
  .recipient-listbox{width:min(100%,520px);max-height:min(280px,40vh)}
  .recipient-listbox>[role="option"]{min-height:40px;display:flex;align-items:center;justify-content:space-between;gap:var(--space-3);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .recipient-listbox>[role="option"][aria-disabled="true"]{color:var(--muted-2)}
  /* 8. Forum settings and other form rows: consistent field rhythm. */
  .editorial-workbench .forum-map-table td,.editorial-workbench .forum-map-table th{padding:var(--space-3)}
  .editorial-workbench .forum-map-table select{width:100%}
  .editorial-workbench .section-card form .button-row{margin-top:var(--space-4)}
  /* ---- round 1 fixes ---- */
  .editorial-workbench dialog{background:var(--bg2)}
  .editorial-workbench .production-context #panel-notifications>.production-notifications>.production-settings-section{padding:var(--space-5) 0}
  .production-context .production-notification-heading,.production-context .production-routing-editor>.page-heading{min-height:var(--ds-btn-h)}
  .production-context .production-routing-editor{gap:var(--space-4)}
  .production-context .production-routing-editor table thead th:nth-child(2),.production-context .production-routing-editor tbody>[data-routing-row]>td:nth-child(2){width:40%;text-align:left}
  .production-context .production-routing-editor .production-wfa-recipient-row[data-wfa-additional]{grid-template-columns:9rem minmax(0,1fr)}
  .production-context .production-routing-editor .production-wfa-recipient-row[data-wfa-additional] [data-wfa-add-target]{grid-column:2;justify-self:start}
  /* ---- round 2 fixes: horizontal rhythm (label column next to its value, no far-right drift) ---- */
  .production-context .production-routing-editor table thead th:nth-child(1),.production-context .production-routing-editor tbody>[data-routing-row]>th{width:18rem}
  .production-context .production-routing-editor table thead th:nth-child(2),.production-context .production-routing-editor tbody>[data-routing-row]>td:nth-child(2){width:auto}
  .editorial-workbench .forum-map-table{table-layout:fixed;width:100%}
  .editorial-workbench .forum-map-table tr>*:first-child{width:16rem}
  .editorial-workbench .forum-map-table select{width:100%;max-width:32rem}
  .production-team-col-member{width:13rem}.production-team-col-role{width:6.5rem}.production-team-col-position{width:9rem}.production-team-col-discord{width:auto}.production-team-col-status{width:10.5rem}.production-team-col-actions{width:15rem}
  .production-context .production-routing-editor .wizard-plan-table th:first-child,.production-context .production-routing-editor .wizard-plan-table td:first-child{width:18rem}
  .production-context .production-routing-editor .wizard-plan-table th:last-child,.production-context .production-routing-editor .wizard-plan-table td:last-child{width:auto;text-align:left}
  .production-context .production-notification-heading,.production-context .production-routing-editor>.page-heading{flex-direction:row;flex-wrap:wrap;text-align:left}
  .editorial-workbench .production-storage-actions .btn,.editorial-workbench .production-storage-control-row .btn{height:auto;min-height:var(--control-height-standard,44px)}
  .editorial-workbench .connection-endpoint-reset{min-height:var(--ds-btn-h-compact);min-width:64px}
  /* A button beside an input takes the input's height (44px) so the row reads as one control. */
  .editorial-workbench .connection-external-url-controls .btn,.editorial-workbench .connection-external-url-controls .btn-ghost{min-height:var(--control-height-standard,44px)}
  .editorial-workbench .connection-endpoint-reset,.editorial-workbench .connection-host-manual .connection-endpoint-reset{height:var(--ds-btn-h-compact);min-height:var(--ds-btn-h-compact);padding-block:0}
  @media(max-width:760px){.production-context .production-routing-editor .wizard-plan-table th:first-child,.production-context .production-routing-editor .wizard-plan-table td:first-child,.production-context .production-routing-editor .wizard-plan-table th:last-child,.production-context .production-routing-editor .wizard-plan-table td:last-child{width:auto!important}.production-context .production-routing-editor .wizard-plan-table [data-routing-row]>th{display:block;padding:0}.production-context .production-routing-editor .wizard-plan-table [data-routing-row]>td{padding:0 0 0 var(--space-5)!important}}
  @media(min-width:761px){.editorial-workbench .production-team-supervisor-scope{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;line-clamp:2;overflow:hidden}}
  /* Handoff matrix: Task Types down the side, product types across the top. */
  .handoff-matrix-wrap{overflow-x:auto;max-width:100%;position:relative}
  .handoff-matrix{width:100%;table-layout:fixed;border-collapse:collapse}
  .handoff-matrix th,.handoff-matrix td{vertical-align:middle;text-align:center;padding:4px 2px}
  .handoff-matrix thead th{white-space:nowrap;font-size:12px;font-weight:600;padding:8px 4px;overflow:hidden;text-overflow:ellipsis}
  .handoff-matrix thead th.handoff-matrix-corner{text-align:left;width:120px;min-width:100px}
  .handoff-matrix tbody th[scope="row"]{position:sticky;left:0;z-index:2;background:var(--surface-page,#111);white-space:nowrap;text-align:left;padding:4px 8px;font-size:12px;font-weight:500;overflow:hidden;text-overflow:ellipsis;width:120px;min-width:100px}
  .handoff-matrix-corner{font-weight:500}
  .handoff-axis-task,.handoff-axis-product{display:inline-block;color:var(--muted-2);font-size:11px}
  .handoff-cell{position:relative;height:44px;padding:2px;cursor:pointer;background:transparent;transition:background .15s ease}
  .handoff-matrix td.handoff-cell{padding:2px}
  .handoff-cell:hover{background:rgba(255,255,255,.04)}
  .handoff-cell:focus-within{outline:none}
  .handoff-cell.is-editing{z-index:20;background:rgba(255,255,255,.08)}
  .handoff-view{display:flex;align-items:center;justify-content:center;width:100%;height:100%;min-height:36px;border-radius:4px;outline:none}
  .handoff-view:focus-visible{outline:2px solid var(--border-focus,#fc8742)!important;outline-offset:1px!important}
  .handoff-chip{display:flex;flex-direction:column;align-items:center;justify-content:center;min-width:0;max-width:100%;padding:2px 5px;border-radius:4px;font-size:10.5px;font-weight:500;line-height:1.2;box-sizing:border-box;overflow:hidden}
  .handoff-chip-flow{max-width:100%;white-space:nowrap}
  .handoff-chip-targets{max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;opacity:.9}
  .handoff-chip-hand{background:rgba(252,135,66,.16);border:1px solid rgba(252,135,66,.5);color:#fc8742}
  .handoff-chip-submit{flex-direction:row;background:rgba(109,195,255,.16);border:1px solid rgba(109,195,255,.5);color:#6dc3ff;font-size:11px;padding:2px 6px}
  .handoff-dot{display:inline-block;color:rgba(255,255,255,.25);font-size:18px;line-height:1;user-select:none}
  .handoff-edit{display:none;position:absolute;top:100%;left:0;z-index:100;width:240px;background:var(--surface-overlay,#1c1d22);border:1px solid rgba(252,135,66,.5);border-radius:8px;box-shadow:0 12px 32px rgba(0,0,0,.7);padding:10px 12px;text-align:left;color:var(--text-primary,#fff);cursor:default}
  .handoff-cell.is-editing .handoff-edit{display:block}
  .handoff-matrix td:nth-last-child(-n+4) .handoff-edit{left:auto;right:0}
  .handoff-matrix tr:nth-last-child(-n+3) .handoff-edit{top:auto;bottom:100%}
  .handoff-edit-header{display:flex;justify-content:space-between;align-items:center;margin-bottom:8px;padding-bottom:4px;border-bottom:1px solid var(--divider-color,rgba(255,255,255,.1))}
  .handoff-edit-title{font-size:12px;font-weight:600;color:var(--muted-2,#aaa);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .handoff-edit-close{background:transparent;border:none;color:var(--muted,#888);font-size:16px;cursor:pointer;padding:0 4px;line-height:1;border-radius:4px}
  .handoff-edit-close:hover{color:#fff}
  .handoff-edit-field{margin-bottom:8px}
  .handoff-edit-field select{width:100%;font-size:12px;min-height:30px;height:30px;padding:2px 6px}
  .handoff-notify-list{max-height:110px;overflow-y:auto;padding:4px;background:rgba(0,0,0,.25);border-radius:4px;margin-top:4px}
  .handoff-notify-list .checkbox-label{display:flex;align-items:center;gap:6px;font-size:11px;margin:3px 0;cursor:pointer;text-transform:none;letter-spacing:normal;font-family:inherit}
  .handoff-edit-footer{display:flex;justify-content:flex-end;margin-top:6px}
  .handoff-edit-done{padding:3px 10px;font-size:12px;min-height:26px;border-radius:6px}
  /* Products chips */
  .handoff-products-wrap{display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin-top:8px}
  .handoff-product-chip{display:inline-flex;align-items:center;gap:6px;background:rgba(255,255,255,.05);border:1px solid var(--border-default,rgba(255,255,255,.15));border-radius:9999px;padding:3px 10px;transition:border-color .15s ease,background .15s ease}
  .handoff-product-chip:hover{border-color:rgba(255,255,255,.3);background:rgba(255,255,255,.08)}
  .handoff-product-chip:focus-within{border-color:var(--accent,#fc8742);background:rgba(255,255,255,.08)}
  .handoff-product-chip-add{border-style:dashed;border-color:var(--border-subtle,rgba(255,255,255,.25));background:transparent}
  .handoff-product-chip-add:hover{border-color:var(--accent,#fc8742)}
  .handoff-product-chip-add:focus-within{border-style:solid;border-color:var(--accent,#fc8742)}
  .handoff-products-wrap .handoff-product-chip input.handoff-product-input{background:transparent;border:none;width:auto;min-height:0;height:auto;color:var(--text-primary,#fff);font-family:inherit;font-size:13px;padding:0 2px;margin:0;box-shadow:none!important;outline:none;min-width:3.5rem;max-width:14rem;field-sizing:content;box-sizing:content-box}
  .handoff-product-input:focus-visible{outline:2px solid var(--border-focus,#fc8742)!important;outline-offset:2px!important;border-radius:4px}
  .handoff-products-wrap .handoff-product-chip-add input.handoff-product-input{min-width:8rem;color:var(--muted,#999)}
  .handoff-products-wrap .handoff-product-chip-add input.handoff-product-input:focus{color:var(--text-primary,#fff)}
  /* Narrow viewports scroll the matrix instead of crushing 13 columns to nothing. */
  @media(max-width:1024px){.handoff-matrix{min-width:820px}}
  /* Keyboard focus is always visible on every input, select and textarea; local rules that flatten a control's border or shadow must not hide it. */
  input:focus-visible,select:focus-visible,textarea:focus-visible{outline:2px solid var(--border-focus)!important;outline-offset:2px!important}
  input:not([type="checkbox"]):not([type="radio"]):focus-visible,select:focus-visible,textarea:focus-visible{box-shadow:0 0 0 3px rgba(109,195,255,.35)!important}
  /* Team table between 761px and 1024px: the Discord column keeps room for the @name. */
  @media(min-width:761px) and (max-width:1100px){.production-team-col-member{width:20%}.production-team-col-role{width:15%}.production-team-col-position{width:20%}.production-team-col-discord{width:28%}.production-team-col-status{width:17%}}
  /* UI fix round 2 (2026-11-24, owner-approved mocks): connection settings,
     status -> role boxes, handoff wiring editor, system status rows and the
     audit log filters. Sections group by spacing and hairlines instead of
     stacked cards; spacing follows a 4px grid. */
  .conn-field-label{display:block;font-size:13px;color:var(--muted-2);margin:12px 0 6px}
  .connections-card .conn-field-label:first-of-type{margin-top:0}
  /* A settings row states the saved value; its control changes it. */
  .conn-field-head{display:flex;align-items:baseline;justify-content:space-between;gap:12px;margin:12px 0 6px}
  .conn-field-head .conn-field-label{margin:0}
  .conn-field-state{font-size:13px;color:var(--text);min-width:0;overflow-wrap:anywhere;text-align:right}
  .conn-field-state.is-unset{color:var(--muted-2)}
  /* A saved secret renders as a read-only field-shaped mask; the value itself never renders. */
  .conn-secret-field{margin-top:12px}
  .connections-card .connections-card-header+.conn-secret-field{margin-top:0}
  .conn-robox{display:flex;align-items:center;min-height:36px;padding:0 12px;border:1px solid var(--line);border-radius:8px;background:rgba(0,0,0,.25);color:var(--muted-2);font-size:11px;letter-spacing:3px;overflow:hidden;white-space:nowrap}
  .conn-robox.is-unset{letter-spacing:0;font-size:13px}
  .conn-status-note{margin-top:0}
  .conn-note{font-size:12px;color:var(--muted);margin-top:6px}
  .conn-kvrow{display:flex;align-items:baseline;justify-content:space-between;gap:12px;margin-top:14px;padding-top:14px;border-top:1px solid var(--line)}
  .conn-kvrow .k{font-size:13px;color:var(--muted-2);flex:none}
  .conn-kvrow .v{font-size:13px;text-align:right;min-width:0;overflow-wrap:anywhere}
  .conn-kvrow .v.is-unset{color:var(--muted-2)}
  /* A row directly under the card header continues the header, so it carries
     no separating hairline of its own. */
  .connections-card .connections-card-header+.conn-kvrow{margin-top:12px;padding-top:0;border-top:0}
  .conn-invite-block{margin-top:14px;padding-top:14px;border-top:1px solid var(--line)}
  .conn-invite-block .conn-field-label{margin:0 0 6px}
  .conn-invite-line{display:flex;align-items:center;gap:8px;min-width:0}
  .conn-invite-link{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:12.5px}
  .conn-invite-perms{margin-top:8px}
  .conn-invite-perms>summary{cursor:pointer;list-style:none;font-size:12px;color:var(--muted-2);display:flex;align-items:center;gap:6px}
  .conn-invite-perms>summary::-webkit-details-marker{display:none}
  .conn-invite-perms>summary .chev{color:var(--muted)}
  .conn-invite-perms[open]>summary .chev{transform:rotate(90deg)}
  .conn-invite-perms>.conn-note{margin-top:4px}
  .connections-card .conn-copy-btn{min-height:28px;min-width:0;padding:0 10px;font-size:12px}
  .conn-card-actions{margin-top:auto;padding-top:16px}
  .connections-card .conn-card-actions{border-top:1px solid var(--line)}
  .hostrow{min-width:0}
  .hostval{overflow-wrap:anywhere}
  .flat-section{margin-top:24px;padding-top:20px;border-top:1px solid var(--line)}
  .flat-section-head{display:flex;align-items:center;justify-content:space-between;gap:12px}
  .flat-section-head h2{margin:0}
  .seg{display:inline-flex;border:1px solid var(--line);border-radius:16px;background:rgba(255,255,255,.03);padding:2px;gap:2px}
  .seg button,.seg a{height:28px;padding:0 16px;border:0;border-radius:14px;background:transparent;color:var(--muted);font-size:13px;cursor:pointer;font-family:inherit;text-decoration:none;display:inline-flex;align-items:center}
  .seg button.on,.seg a.on{background:var(--accent-2);color:#221503;font-weight:700}
  .connection-advanced-details{margin-top:14px;padding-top:14px;border-top:1px solid var(--line)}
  .connection-advanced-details>summary{cursor:pointer;font-size:13.5px;font-weight:600;display:flex;align-items:center;justify-content:space-between;list-style:none}
  .connection-advanced-details>summary::-webkit-details-marker{display:none}
  .connection-advanced-details>summary .chev{color:var(--muted);font-weight:400}
  .role-boxes{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px;margin-top:12px}
  .role-box{display:flex;flex-direction:column;border:1px solid var(--line);border-radius:10px;background:rgba(255,255,255,.015);padding:12px;min-height:88px;min-width:0}
  .role-box-head{display:flex;align-items:center;gap:6px;font-size:13px;font-weight:600;margin-bottom:10px}
  .role-box-head .dot{width:8px;height:8px;border-radius:50%;flex:none}
  .role-box-head .cnt{margin-left:auto;color:var(--muted);font-size:12px;font-weight:400}
  .role-box-chips{display:flex;flex-wrap:wrap;align-items:flex-start}
  .role-chip{display:inline-flex;align-items:center;gap:6px;margin:0 6px 6px 0;padding:3px 4px 3px 10px;border:1px solid var(--line);border-radius:6px;background:rgba(255,255,255,.03);font-size:12.5px;max-width:100%}
  .role-chip button{border:0;background:transparent;color:var(--muted);cursor:pointer;font-size:13px;padding:0 3px;font-family:inherit;line-height:1}
  .role-chip button:hover{color:var(--ink)}
  .role-chip-static{padding:3px 10px}
  .role-box-add{display:flex;gap:6px;align-items:center;margin-top:auto;padding-top:8px}
  .role-box-add select{flex:1;min-width:0;height:30px;font-size:12.5px}
  .role-box-add .btn{flex:none;height:30px;padding:0 12px;font-size:12.5px}
  .role-tray{border:1px dashed rgba(255,255,255,.18);border-radius:10px;padding:12px;margin-top:12px}
  .role-tray-head{font-size:13px;font-weight:600;color:var(--muted-2);margin-bottom:10px}
  .route-item{border-bottom:1px solid var(--line)}
  .route-row{display:flex;align-items:flex-start;gap:12px;padding:10px 0}
  .route-row .route-src{width:150px;flex:none;font-size:13.5px;padding-top:4px}
  .route-row-body{flex:1;min-width:0;display:flex;flex-wrap:wrap;align-items:center;gap:6px 8px}
  .route-row-actions{flex:none;margin-left:auto}
  .route-chips{display:inline-flex;flex-wrap:wrap;gap:6px;align-items:center;min-height:26px;min-width:0}
  .route-chip{display:inline-flex;align-items:center;gap:6px;height:26px;padding:0 4px 0 10px;border:1px solid var(--line);border-radius:13px;background:rgba(255,255,255,.03);font-size:12.5px}
  .route-chip button{border:0;background:transparent;color:var(--muted);cursor:pointer;font-size:13px;padding:0 3px;font-family:inherit}
  .route-chip-static{padding:0 10px;color:var(--muted-2)}
  .route-none-label{color:var(--muted);font-size:13px}
  .route-editor{flex:none;margin-left:auto;display:inline-flex;align-items:center;gap:6px;flex-wrap:wrap}
  .route-targets-editor{display:inline-flex;align-items:center;gap:6px;flex-wrap:wrap;margin-top:0}
  .route-add-line{display:inline-flex;gap:6px;align-items:center;flex-wrap:nowrap;margin-top:0}
  .route-add-line select,.handoff-override-row select{width:auto;min-width:150px;max-width:220px;height:30px;min-height:30px;font-size:12.5px;padding:0 26px 0 10px;flex:none}
  .route-add-line .btn.sm,.handoff-override-row .btn-ghost.sm{height:30px;min-height:30px;padding:0 12px;font-size:12.5px;flex:none}
  .audit-filter-form{display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin:16px 0 4px}
  .audit-filter-form .lbl{font-size:12.5px;color:var(--muted)}
  .audit-filter-form .right{margin-left:auto;display:flex;align-items:center;gap:8px;flex-wrap:wrap}
  .audit-filter-form .count{font-size:12.5px;color:var(--muted);font-variant-numeric:tabular-nums;margin-left:8px}
  .audit-filter-form select{height:32px;width:auto}
  .current-problem-row{display:flex;gap:10px;align-items:flex-start;margin-top:10px}
  .current-problem-row .dot{width:9px;height:9px;border-radius:50%;background:#c45656;margin-top:6px;flex:none}
  .current-problem-row .body{flex:1;font-size:13.5px;min-width:0}
  .current-problem-row .sub{font-size:12.5px;color:var(--muted);margin-top:2px}
  .current-problem-row.is-transient .dot{background:var(--warning)}
  .current-problem-row.is-transient .body{color:var(--muted)}
  .current-problem-row .linkbtn{flex:none;background:none;border:0;color:var(--accent-2);font-size:12.5px;cursor:pointer;white-space:nowrap;text-decoration:none}
  @media (max-width:640px){.current-problem-row{flex-wrap:wrap}.current-problem-row .body{flex:1 1 0}.current-problem-row .linkbtn{flex:1 1 100%;margin-left:19px}}
  .system-status-sections .pipeline-health-action{height:32px;display:inline-flex;align-items:center}
  .handoff-override-row{display:flex;align-items:flex-start;gap:12px;padding:10px 0;border-bottom:1px solid var(--line)}
  .handoff-override-row .src{width:150px;flex:none;font-size:13.5px;padding-top:4px}
  .handoff-override-row .inh{font-size:12.5px;color:var(--muted);min-width:0}
  .handoff-override-row .inh.is-override{color:var(--accent-2);font-weight:600}
  .handoff-override-editor{flex:none;margin-left:auto;display:inline-flex;align-items:center;gap:6px;flex-wrap:wrap;padding:0}
  .route-item[hidden],.route-row[hidden],.route-editor[hidden],.route-targets-editor[hidden],.handoff-override-row select[hidden],[data-handoff-override-root] select[hidden],[data-handoff-noassignee-summary][hidden],[data-handoff-member-summary][hidden],[data-handoff-noassignee-note][hidden],.handoff-override-editor[hidden],.handoff-override-row [data-ov-reset][hidden],.handoff-override-row [data-handoff-summary][hidden],.route-edit-actions[hidden],[data-route-edit-start][hidden],[data-route-back][hidden],.editorial-workbench .btn[hidden],.editorial-workbench .btn-ghost[hidden]{display:none}
  .editorial-workbench .connection-external-url-controls .btn,.editorial-workbench .connection-external-url-controls .btn-ghost{flex:0 0 auto;width:auto;white-space:nowrap}
  .system-status-sections .system-observability-grid{margin-top:var(--system-status-heading-to-content)}
  @media(max-width:760px){.role-boxes{grid-template-columns:1fr}.route-row,.handoff-override-row{flex-direction:column;gap:6px}.route-row .route-src,.handoff-override-row .src{width:auto;padding-top:0}.route-editor,.handoff-override-editor{margin-left:0}.conn-kvrow{flex-direction:column;align-items:flex-start}.conn-kvrow .v{text-align:left}.conn-field-head{flex-direction:column;align-items:flex-start;gap:2px}.conn-field-state{text-align:left}}
  /* Connection settings (/bot/admin/bot): wide horizontal receiver band matching connection cards. */
  .editorial-workbench .connections-receiver-section{border-radius:8px;padding:14px;background:var(--surface-subtle);border-color:rgba(255,255,255,.14);box-shadow:inset 0 1px 0 rgba(255,255,255,.045);margin-top:16px}
  .editorial-workbench .connections-edit-stack .connections-receiver-section{margin-top:0}
  .editorial-workbench .connections-receiver-section .connections-card-header{margin-bottom:8px}
  .editorial-workbench .connections-receiver-section .connection-save-form{display:flex;flex-direction:column;margin-top:12px}
  .editorial-workbench .connections-receiver-fields-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px;align-items:start;margin-bottom:10px}
  .editorial-workbench .connections-receiver-fields-grid .connection-form-field{margin-bottom:0}
  .editorial-workbench .connections-receiver-section .connections-actions{margin-top:14px;padding-top:12px;justify-content:flex-start}
  @media(max-width:760px){.editorial-workbench .connections-receiver-fields-grid{grid-template-columns:1fr;gap:10px}}
`

func shellHeadExtras() string {
	return `<script>
(function(){
  try {
    var qs = new URLSearchParams(window.location.search);
    var current = qs.get('lang');
    var stored = localStorage.getItem('admin_lang');
    if (!current && stored) {
      qs.set('lang', stored);
      window.location.replace(window.location.pathname + '?' + qs.toString());
      return;
    }
    if (current) {
      localStorage.setItem('admin_lang', current);
    }
  } catch (e) {}
})();
</script><style>.wizard-plan-table tbody tr{cursor:grab}.wizard-plan-table tbody tr:focus-visible{outline:2px solid var(--accent-2);outline-offset:-2px}.wizard-plan-table tbody tr.drag-over{box-shadow:inset 0 -3px 0 var(--accent-2)}.wizard-exclude{width:28px;height:28px;border:0;border-radius:7px;background:transparent;color:var(--muted);cursor:pointer;white-space:nowrap;word-break:keep-all}.wizard-exclude:hover,.wizard-exclude:focus-visible{color:#ffae8b;background:rgba(255,141,72,.12);outline:2px solid rgba(255,141,72,.5);outline-offset:2px}.wizard-add-task-type{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.wizard-add-task-type-options{display:flex;align-items:end;gap:8px;flex-wrap:wrap}.wizard-add-task-type-options label{width:100%;margin:0}.wizard-add-task-type-options select{min-width:220px;max-width:100%}.wizard-add-toggle[disabled]{cursor:not-allowed;opacity:.6}.production-routing-editor .routing-destination-select{color-scheme:dark}.production-routing-editor .routing-destination-select option{background:#191a1e;color:#f7f7f4}.production-routing-editor .routing-destination-select:focus{outline:2px solid rgba(255,141,72,.35);outline-offset:1px}.routing-delete-dialog{z-index:1001;background:#17181c;border-color:rgba(255,106,80,.72);box-shadow:0 24px 70px rgba(0,0,0,.62)}.routing-delete-dialog::backdrop{background:rgba(0,0,0,.84)}.routing-delete-dialog .btn-danger{background:#b63b2d;border-color:#ef6a59;color:#fff8f5;box-shadow:none}.routing-delete-dialog .btn-danger:disabled{opacity:.5;filter:saturate(.45);cursor:not-allowed}.production-list-link{display:block;min-width:0;padding:2px 6px;border-radius:8px;color:inherit;text-decoration:none}.production-list-link:hover .production-list-open,.production-list-link:focus-visible .production-list-open{text-decoration:underline}.production-list-link:focus-visible{outline:2px solid var(--accent-2);outline-offset:2px}.production-list-open{color:var(--muted);font-size:12px;white-space:nowrap}.wizard-confirm-control{text-transform:none;letter-spacing:normal;font-family:inherit}</style>`
}

// langSelectHTML renders the UI language pull-down. Each option carries the
// page URL for its language (page state kept, flash params dropped), so the
// onchange handler only navigates.
func langSelectHTML(r *http.Request, lang string) string {
	var options strings.Builder
	for _, language := range locales.Selectable(uiText["en"]) {
		selected := ""
		if language.Code == lang {
			selected = " selected"
		}
		options.WriteString(`<option value="` + html.EscapeString(language.Code) + `" data-href="` + html.EscapeString(langURL(r, language.Code)) + `"` + selected + `>` + html.EscapeString(language.NativeName) + `</option>`)
	}
	return `<select class="lang-select" aria-label="` + html.EscapeString(tr(lang, "copy.language")) + `" onchange="location.href=this.options[this.selectedIndex].getAttribute('data-href')">` + options.String() + `</select>`
}

func baseAdminJS(lang string) string {
	requiredPrompt := tr(lang, "ui.enter_the_exact_confirmation_phrase_shown")
	authorizingText := tr(lang, "ui.authorizing")
	return fmt.Sprintf(`
<script>
(function(){
  var modal = document.getElementById('deleteModal');
  var textEl = document.getElementById('deleteModalText');
  var helperEl = document.getElementById('deleteModalHelper');
  var inputWrap = document.getElementById('deleteModalInputWrap');
  var inputEl = document.getElementById('deleteModalInput');
  var expectedEl = document.getElementById('deleteModalExpected');
  var confirmBtn = document.getElementById('deleteConfirmBtn');
  var cancelBtn = document.getElementById('deleteCancelBtn');
  var activeForm = null;
	var activeCallback = null;
	var activeTrigger = null;
	var expectedValue = "";
	var savingLabel = %q;
	var removePrefix = %q;
	if(modal){ modal.setAttribute('aria-hidden', 'true'); modal.setAttribute('aria-describedby', 'deleteModalText'); }

  function closeModal(){
    if(!modal){ return; }
    modal.classList.remove('open');
    activeForm = null;
    activeCallback = null;
    expectedValue = "";
    if(inputEl){ inputEl.value = ""; }
    if(inputWrap){ inputWrap.classList.add('hidden'); }
		if(helperEl){ helperEl.classList.add('hidden'); }
		if(confirmBtn){ confirmBtn.disabled = false; }
		modal.setAttribute('aria-hidden', 'true');
    if(activeTrigger && activeTrigger.focus){ activeTrigger.focus(); }
    activeTrigger = null;
  }

  function focusableInModal(){
    if(!modal){ return []; }
    return Array.prototype.slice.call(
      modal.querySelectorAll('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])')
    ).filter(function(node){
      return !node.disabled && node.offsetParent !== null;
    });
  }

  function syncConfirmState(){
    if(!confirmBtn){ return; }
    if(!expectedValue){
      confirmBtn.disabled = false;
      return;
    }
    confirmBtn.disabled = !inputEl || inputEl.value !== expectedValue;
  }

	document.querySelectorAll('form').forEach(function(form){
		var action = form.querySelector('input[name="action"]');
		if(action && ['remove_global_link','remove_production_user'].indexOf(action.value) !== -1){
			form.classList.add('delete-form');
			if(!form.getAttribute('data-confirm')){
				var context = form.closest('tr, li');
				var target = '';
				if(context){
					target = Array.prototype.slice.call(context.querySelectorAll('strong, small, td')).map(function(node){ return node.textContent.trim(); }).filter(Boolean).slice(0, 3).join(' / ');
				}
				form.setAttribute('data-confirm', removePrefix + (target || %q));
			}
		}
	});

	// Every confirmation goes through this one dialog: delete forms open it on
	// submit, and scripts call window.kitsusyncConfirm instead of the browser dialog.
	function openConfirm(message, required, trigger, form, callback){
		activeForm = form;
		activeCallback = callback || null;
		activeTrigger = trigger;
		textEl.textContent = message || '';
		expectedValue = required || '';
		if(expectedValue){
			inputWrap.classList.remove('hidden');
			helperEl.classList.remove('hidden');
			expectedEl.textContent = expectedValue;
			helperEl.textContent = %q;
		} else {
			inputWrap.classList.add('hidden');
			helperEl.classList.add('hidden');
		}
		inputEl.value = '';
		syncConfirmState();
		modal.classList.add('open');
		modal.setAttribute('aria-hidden', 'false');
		window.setTimeout(function(){
			if(expectedValue && inputEl){ inputEl.focus(); }
			else if(cancelBtn){ cancelBtn.focus(); }
		}, 20);
	}
	window.kitsusyncConfirm = function(message, callback, trigger){
		if(!modal){ callback(); return; }
		openConfirm(message, '', trigger || null, null, callback);
	};

	document.querySelectorAll('form.delete-form').forEach(function(form){
    form.addEventListener('submit', function(event){
      if(!modal){ return; }
      event.preventDefault();
      openConfirm(form.getAttribute('data-confirm'), form.getAttribute('data-require-text'), event.submitter || form.querySelector('button[type="submit"]'), form, null);
    });
  });

  document.querySelectorAll('form').forEach(function(form){
	if(form.classList.contains('delete-form') || form.classList.contains('wizard-plan-form')){ return; }
    form.addEventListener('submit', function(event){
      if(form.dataset.submitting === '1'){
        event.preventDefault();
        return;
      }
      form.dataset.submitting = '1';
      var submitter = event.submitter;
      form.querySelectorAll('button[type="submit"], input[type="submit"]').forEach(function(button){
        if(button === submitter){ return; }
        button.disabled = true;
        if(button.tagName === 'BUTTON'){
          button.dataset.originalText = button.textContent;
          button.textContent = savingLabel;
        }
      });
    });
  });

  if(inputEl){ inputEl.addEventListener('input', syncConfirmState); }
  if(confirmBtn){
    confirmBtn.addEventListener('click', function(){
      if(activeCallback && !confirmBtn.disabled){
        var callback = activeCallback;
        closeModal();
        callback();
        return;
      }
      if(activeForm && !confirmBtn.disabled){
        if(expectedValue){
          var hidden = activeForm.querySelector('input[name="confirm_text"]');
          if(!hidden){
            hidden = document.createElement('input');
            hidden.type = 'hidden';
            hidden.name = 'confirm_text';
            activeForm.appendChild(hidden);
          }
          hidden.value = inputEl.value;
        }
        confirmBtn.disabled = true;
        confirmBtn.textContent = savingLabel;
        activeForm.submit();
      }
    });
  }
  if(cancelBtn){ cancelBtn.addEventListener('click', closeModal); }
  if(modal){
    modal.addEventListener('click', function(event){
      if(event.target === modal){ closeModal(); }
    });
  }
  document.addEventListener('keydown', function(event){
    if(!modal || !modal.classList.contains('open')){ return; }
    if(event.key === 'Escape'){ closeModal(); return; }
    if(event.key !== 'Tab'){ return; }
    var items = focusableInModal();
    if(items.length === 0){ return; }
    var first = items[0];
    var last = items[items.length - 1];
    if(event.shiftKey && document.activeElement === first){
      event.preventDefault();
      last.focus();
      return;
    }
    if(!event.shiftKey && document.activeElement === last){
      event.preventDefault();
      first.focus();
    }
  });

  document.querySelectorAll('[data-edit-lock-link]').forEach(function(link){
    link.addEventListener('click', function(){
      link.dataset.originalText = link.textContent;
      link.textContent = %q;
    });
  });
})();

// Toggle custom channel name input in the "Add channel" form.
// Called by the channel preset <select> onchange handler.
window.toggleCustomInput = function(pid, val){
  var wrap = document.getElementById('chCustomWrap_' + pid);
  var input = document.getElementById('chCustomInput_' + pid);
  if(!wrap){ return; }
  var show = val === '__custom__';
  wrap.style.display = show ? '' : 'none';
  if(input){ input.required = show; }
};
	</script>`, tr(lang, "storage.saving"), tr(lang, "ui.this_will_remove_the_link_target"), tr(lang, "ui.review_the_target"), requiredPrompt, authorizingText)
}

func authNoticeHTML(lang, title, body string) string {
	return fmt.Sprintf(`<div class="section-card glass"><h3>%s</h3><p class="hint">%s</p></div>`, title, body)
}

func appShell(title, subtitle, lang string, r *http.Request, nav string, body string) string {
	bodyClass := "public-surface"
	if nav != "" {
		bodyClass = "admin-surface"
	}
	return appShellWithSurface(title, subtitle, lang, r, nav, bodyClass, body)
}

func appShellWithSurface(title, subtitle, lang string, r *http.Request, nav, bodyClass, body string) string {
	subHTML := ""
	if subtitle != "" {
		subHTML = `<div class="brand-sub">` + subtitle + `</div>`
	}
	homeHref := appendLang("/bot/admin", lang)
	if r != nil {
		homeHref = withLang("/bot/admin", r)
	}
	navHTML := ""
	if nav != "" {
		mobileLabel := tr(lang, "ui.menu")
		navHTML = `<nav class="primary-nav" aria-label="Primary navigation">` + nav + `<details class="mobile-nav glass"><summary>` + esc(mobileLabel) + `</summary>` + nav + `</details></nav>`
	}
	background, backgroundScript := backgroundForSurface(bodyClass)
	return fmt.Sprintf(`<!doctype html>
<html lang="%s">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="icon" href="/favicon.ico" type="image/x-icon">
<link rel="icon" href="/kitsusync.svg" type="image/svg+xml">
<title>%s</title>
<style>%s</style>
%s
</head>
<body class="%s">
%s
<a class="skip-link" href="#main-content">%s</a>
<div class="shell">
  <div class="topbar">
    <a class="brand-block" href="%s" aria-label="KitsuSync home">
      <div>
        <div class="eyebrow">Kitsu x Discord</div>
        <div class="brand-title">%s</div>
        %s
      </div>
    </a>
    <div class="top-actions">
      %s
      %s
    </div>
  </div>
  <main id="main-content">
  <div id="ui-status" class="sr-only" aria-live="polite" aria-atomic="true"></div>
  %s
  </main>
</div>
%s
</body>
</html>`, lang, title, adminThemeCSS, shellHeadExtras(), bodyClass, background, tr(lang, "ui.skip_to_content"), homeHref, title, subHTML, navHTML, langSelectHTML(r, lang), body, backgroundScript)
}
