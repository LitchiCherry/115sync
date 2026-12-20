import { createServer } from 'vite';
import { chromium } from 'playwright-core';

const views = {
  activity: '连接总览',
  overview: '连接总览',
  tasks: '任务列表',
  history: '历史记录',
  schedule: '同步计划',
  settings: '连接设置',
};
const view = process.argv[2];
if (!(view in views)) throw Error('Unknown console view');
const server = await createServer({
  configFile: false, server: { host: '127.0.0.1', port: 5176, strictPort: true },
  esbuild: { jsx: 'automatic' },
});
await server.listen();
const browser = await chromium.launch();
try {
  const now = Math.floor(Date.now()/1000);
  const remote = {
    id:'preview', name:'115 网盘 · 示例连接', driver:'pan115', status:'ready', last_error:'',
    config:{login_mode:'cookie',root_folder_id:'0'}, proxy_url:'', crypt_enabled:false,
    created_at:now-3600, updated_at:now, rate_limit_qps:0, polling_interval_sec:300,
    bandwidth_up_kbps:0, bandwidth_down_kbps:0, schedule_enabled:true,
    schedule_grid:Array.from({length:7},(_,day)=>Array.from({length:24},(_,hour)=>day>=5 || hour<8 || hour>=20)),
  };
  const makeTask = (id, local, cloud, status, mode) => ({
    id, remote_id:remote.id, remote_driver:'pan115', local_path:local, remote_path:cloud,
    status, mode, enabled:true, last_error:'', created_at:now-3600, last_sync_at:now-180,
    ignore_rules:[], concurrency:2, bandwidth_up_kbps:0, bandwidth_down_kbps:0,
    conflict_policy:'keep_both',delete_policy:'trash',sort_order:0,
  });
  const tasks = [
    makeTask('media','/vol00/影视仓库','/NAS 备份/影视仓库','scanning','mirror_upload'),
    makeTask('photos','/vol00/照片归档','/NAS 备份/照片归档','idle','upload_only'),
    makeTask('docs','/vol00/工作文档','/NAS 备份/工作文档','idle','bidirectional'),
  ];
  const logs = [
    {id:3, task_id:'photos',action_type:'upload',rel_path:'2026/12/旅行照片.jpg',status:'ok',bytes:3724848,duration_ms:2200,created_at:now-30},
    {id:2, task_id:'docs',action_type:'download',rel_path:'项目/会议纪要.pdf',status:'ok',bytes:304421,duration_ms:1800,created_at:now-69},
    {id:1, task_id:'media',action_type:'upload',rel_path:'电视剧/节目单.nfo',status:'ok',bytes:4138,duration_ms:8400,created_at:now-121},
  ];
  const fixture = {
    '/api/v1/remotes':[remote], '/api/v1/tasks':tasks, '/api/v1/conflicts':[],
    '/api/v1/system/pending':{items:[],count:0},
    '/api/v1/system/stats':{today_by_remote:{preview:{uploaded_cnt:16,downloaded_cnt:3,bytes_up:27184392,bytes_down:4796241}}},
    '/api/v1/system/health':{tasks:tasks.map(t=>({task_id:t.id,status:t.status,enabled:true,consecutive_failures:0,pending_count:0,last_success_at:t.last_sync_at,last_success_known:true}))},
    '/api/v1/remotes/credential-expiry':[],
    '/api/v1/transfers/active':{transfers:[],task_progress:[],scan_progress:{media:{
      started_at:new Date((now-42)*1000).toISOString(),
      local:{directory:'电视剧/示例剧集',file:'电视剧/示例剧集/S01E02.nfo',dirs:81,files:406,done:true,listing:false},
      remote:{directory:'电视剧/示例剧集',file:'电视剧/示例剧集/S01E01.nfo',dirs:67,files:358,listing:true,phase:'目录条目',page:2,wait:{
        reason:'等待 115 接口响应',since:new Date((now-4)*1000).toISOString(),deadline:new Date((now+54)*1000).toISOString(),
      }},
    }}},
    '/api/v1/logs':logs,
    '/api/v1/logs/search':{items:logs,has_more:false,total:logs.length},
  };
  const page=await browser.newPage({viewport:{width:1360,height:1040},deviceScaleFactor:1});
  await page.route('**/api/v1/**', route => {
    const path=new URL(route.request().url()).pathname;
    if (path in fixture) return route.fulfill({json:{data:fixture[path]}});
    if (/logs|runs|conflict|folder/.test(path)) return route.fulfill({json:{data:[]}});
    return route.fulfill({status:404,json:{error:{code:'PREVIEW',message:'No preview fixture'}}});
  });
  await page.goto('http://127.0.0.1:5176/');
  const nav=page.getByRole('navigation',{name:'连接导航'});
  await nav.getByRole('button',{name:new RegExp(views[view])}).click({timeout:20000});
  await page.getByRole('heading',{name:views[view],exact:true}).waitFor();
  await page.waitForTimeout(1400);
  await page.getByRole('button',{name:'查看实时活动与传输状态',exact:true}).filter({visible:true}).first().click();
  await page.getByText('实时活动',{exact:true}).waitFor();
  await page.waitForTimeout(1200);
  await page.screenshot({path:'/tmp/115sync-'+view+'.jpg',type:'jpeg',quality:72,animations:'disabled'});
} finally {
  await browser.close();
  await server.close();
}
