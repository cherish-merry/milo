package server

import "net/http"

func index(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>MiloHub</title><style>
*{box-sizing:border-box}body{margin:0;color:#202124;background:#f7f8fa;font:14px system-ui,sans-serif}header{height:58px;background:#fff;border-bottom:1px solid #ddd;display:flex;align-items:center;padding:0 28px;gap:12px}header strong{font-size:20px}header span{color:#667085}main{max-width:1080px;margin:0 auto;padding:36px 24px}.toolbar{display:flex;align-items:center;justify-content:space-between;margin-bottom:22px}h1{font-size:26px;margin:0}.search{width:320px;border:1px solid #cfd3da;border-radius:6px;padding:10px 12px}.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(290px,1fr));gap:14px}.card{background:#fff;border:1px solid #ddd;border-radius:7px;padding:18px;text-decoration:none;color:inherit}.card:hover{border-color:#635bff}.name{font-size:17px;font-weight:650;margin-bottom:8px}.path,.meta{color:#667085}.summary{height:42px;overflow:hidden;margin:14px 0}.empty{color:#667085;padding:50px 0;text-align:center}.tabs{display:flex;gap:6px;margin-bottom:18px}.tabs button{border:1px solid #cfd3da;background:#fff;border-radius:6px;padding:7px 14px;font:inherit;cursor:pointer}.tabs button[aria-selected=true]{border-color:#635bff;color:#635bff;font-weight:600}@media(max-width:640px){.toolbar{align-items:stretch;flex-direction:column;gap:16px}.search{width:100%}}
</style></head><body><header><strong>MiloHub</strong><span>Flow · Skill registry</span></header><main><div class="toolbar"><h1>发现可复用的 Flow 和技能</h1><input class="search" placeholder="搜索名称、用途或命名空间"></div><div class="tabs" role="tablist"><button role="tab" data-kind="flows" aria-selected="true">Flow</button><button role="tab" data-kind="skills" aria-selected="false">技能</button></div><div id="list" class="grid"></div></main><script>
const list=document.querySelector('#list'),search=document.querySelector('.search'),tabs=[...document.querySelectorAll('.tabs button')];let timer,kind='flows';
const empty={flows:'暂无已发布的 Flow',skills:'暂无已发布的技能'};
function base(x){return '/api/v1/'+kind+'/'+encodeURIComponent(x.namespace)+'/'+encodeURIComponent(x.name)+'/'+encodeURIComponent(x.version)}
function card(x){if(kind==='flows')return '<a class="card" href="'+base(x)+'/download"><div class="path">'+esc(x.namespace)+'/</div><div class="name">'+esc(x.title||x.name)+'</div><div class="summary">'+esc(x.summary||'暂无简介')+'</div><div class="meta">'+esc(x.version)+' · '+x.nodes+' 个节点 · 下载 JSON</div></a>';
const files=x.files||[],skill=kind==='skills',href=skill&&files[0]?base(x)+'/files/'+encodeURIComponent(files[0].name):base(x);
return '<a class="card" href="'+href+'"><div class="path">'+esc(x.namespace)+'/'+esc(x.name)+'</div><div class="name">'+esc(x.title||x.name)+'</div><div class="summary">'+esc(x.summary||'暂无简介')+'</div><div class="meta">'+esc(x.version)+' · '+(skill?'下载 zip':esc(files.map(f=>f.name).join('、')))+'</div></a>'}
async function load(){const current=kind,r=await fetch('/api/v1/'+kind+'?q='+encodeURIComponent(search.value)),d=await r.json(),items=kind==='flows'?d.flows:d.packages;if(current!==kind)return;list.innerHTML=items?.length?items.map(card).join(''):'<div class="empty">'+empty[kind]+'</div>'}
function esc(s){const e=document.createElement('span');e.textContent=s??'';return e.innerHTML}
tabs.forEach(t=>t.onclick=()=>{kind=t.dataset.kind;tabs.forEach(b=>b.setAttribute('aria-selected',b===t));load()});
search.oninput=()=>{clearTimeout(timer);timer=setTimeout(load,200)};load();
</script></body></html>`))
}
