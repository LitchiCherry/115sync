import { writeFile, unlink } from 'node:fs/promises';
import assert from 'node:assert/strict';
import { createServer } from 'vite';
import { chromium } from 'playwright-core';

const server = await createServer({configFile:false, server:{host:'127.0.0.1', port:5176, strictPort:true}, esbuild:{jsx:'automatic'}});
await writeFile('picker.html',`<!doctype html><meta name="viewport" content="width=device-width"><div id="picker" style="padding:16px"></div>
  <script type="module">
    import React from 'react';
    import {createRoot} from 'react-dom/client';
    import {QueryClient,QueryClientProvider} from '@tanstack/react-query';
    const client=new QueryClient();
    import {TaskScanActivity,useTaskScanProgress} from '/src/components/TaskScanActivity.tsx';
    import Overview from '/src/components/tabs/OverviewTab.tsx';
    import Picker from '/src/components/wizard/ProviderPickerWall.tsx';
    import '/src/styles.css';
    import '/src/console.css';
    import '/src/product.css';
    const root=createRoot(document.querySelector('#picker'));
    function draw(selectedDriver){root.render(React.createElement(QueryClientProvider,{client},React.createElement(Picker,{selectedDriver,onSelectDriver:draw})))}
    function Comparison() {
      const query=useTaskScanProgress([{id:'mirror',status:'diffing'}]);
      const scan=query.data?.scan_progress?.mirror;
      return scan ? React.createElement(TaskScanActivity,{scan,mode:"mirror_upload"}) : null;
    }
    window.renderComparison=()=>root.render(React.createElement(QueryClientProvider,{client},React.createElement(Comparison)));
    window.renderOverview=()=>{
      const noop=()=>{};
      const makeTask=(id,status)=>({id,status,enabled:true,mode:'mirror_upload',local_path:'/vol/'+id,remote_path:'/NAS/'+id,last_error:status==='error'?'云端超时':''});
      root.render(React.createElement(QueryClientProvider,{client},React.createElement(Overview,{
        remote:{id:'115',name:'115 网盘',status:'idle'},tasks:[makeTask('mirror','diffing'),makeTask('failed','error')],
        stats:null,pendingLoading:false,
        onOpenReauth:noop,onSwitchTab:noop,onOpenPending:noop,
      })));
    };
    window.renderEmptyOverview=()=>root.render(React.createElement(QueryClientProvider,{client},React.createElement(Overview,{
      remote:{id:'115',name:'115 网盘',status:'ready'},tasks:[],stats:null,pendingLoading:false,onOpenReauth:()=>{},onSwitchTab:()=>{},onOpenPending:()=>{},
    })));
    draw(null)
  </script>`,{flag:"wx"});
await server.listen();
const browser=await chromium.launch();

// Measure actual browser geometry, not CSS declarations. The line and every
// stage marker must share one horizontal center even while progress is loaded.
async function assertMilestoneAlignment(page, context) {
  const steps=page.locator('.cs-task-steps:visible').first();
  await steps.waitFor();
  const geometry=await steps.evaluate(el=>Array.from(el.querySelectorAll('li'),(li,i)=>{
    const mark=li.querySelector('.cs-task-step-mark').getBoundingClientRect();
    const box=li.getBoundingClientRect();
    const line=getComputedStyle(li,'::after');
    return {marker:mark.top+mark.height/2,connector:i<2?
      box.top+parseFloat(line.top)+parseFloat(line.height)/2:null};
  }));
  assert.equal(geometry.length,3);
  const center=geometry[0].marker;
  assert.ok(geometry.every(({marker,connector})=>Math.abs(marker-center)<=1 &&
    (connector===null || (Number.isFinite(connector)&&Math.abs(connector-center)<=1))),
    context+': '+JSON.stringify(geometry));
  console.log('Milestone alignment verified', context, JSON.stringify(geometry));
}
try {
  for (const width of (process.env.VISUAL_WIDTHS ? process.env.VISUAL_WIDTHS.split(',').map(Number) : [390,960,1100,1280])) {
    const page=await browser.newPage({viewport:{width,height:width === 960 ? 560 : width === 1100 ? 596 : 844}});
    const errors=[];
    page.on('pageerror', error=>errors.push(error.message));
    let checked = 12;
    let stalled = false;
    await page.route('**/api/v1/transfers/active', route => route.fulfill({json:{data:{
      scan_progress:{mirror:{
        started_at:'2026-12-19T08:30:00Z', comparison_step:'核验本地文件',
        checking_path:checked === 12 ? '影视/样片.mkv' : '影视/下一部.mkv', verified_files:checked, verification_total:40,
        local:{directory:'影视',file:'影视/样片.mkv',dirs:3,files:20,listing:false,done:true,finished_at:'2026-12-19T08:31:00Z'},
        remote:{data_at:new Date(Date.now() - (stalled ? 45000 : 0)).toISOString(),received:true,directory:'影视',file:'影视/样片.mkv',dirs:2,files:18,listing:true,
          wait:{reason:'等待 115 接口响应',since:new Date(Date.now()-12000).toISOString(),deadline:new Date(Date.now()+48000).toISOString()}},
      }},
    }}}));
    await page.goto('http://127.0.0.1:5176/picker.html');
    await page.locator('.os-provider').filter({hasText:'115'}).first().click({timeout:20000});
    await page.locator('[role=note]').waitFor();
    for (const theme of ['light','dark']) {
      await page.evaluate(t=>document.body.setAttribute('theme-mode',t),theme);
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
      await page.screenshot({path:'/tmp/provider-'+width+'-'+theme+'.png',fullPage:true});
      console.log('115 picker rendered',width,theme);
    }
    assert.equal(await page.locator('.os-provider').count(), 1);
    await page.evaluate(()=>window.renderComparison());
    await page.getByText(/12 \/ 40 个文件/).waitFor();
    await assertMilestoneAlignment(page, width+' comparison initial');
    await page.getByText('✓ 扫描完成', {exact:true}).waitFor();
    await page.locator('time[datetime="2026-12-19T08:31:00Z"]').waitFor();
    await page.getByText('扫描中', {exact:true}).waitFor();
    await page.getByText('...', {exact:true}).waitFor();
    assert.equal(await page.getByText(/等待 115 接口响应/).count(), 0);
    assert.equal(await page.getByText('影视/样片.mkv', {exact:true}).count(), 0);
    checked = 13;
    await page.getByText(/13 \/ 40 个文件/).waitFor();
    await page.getByText('比对核验 · 32%', {exact:true}).waitFor();
    await assertMilestoneAlignment(page, width+' comparison update');
    stalled = true;
    await page.getByText('扫描暂未推进', {exact:true}).waitFor();
    assert.equal(await page.getByText(/等待 115 接口响应/).count(), 0);
    stalled = false;
    await page.getByText('扫描中', {exact:true}).waitFor();
    await page.screenshot({path:'/tmp/provider-comparison-'+width+'.png',fullPage:true});
    await page.route('**/api/v1/system/health', route => route.fulfill({json:{data:{tasks:[
      {task_id:'mirror',status:'diffing',enabled:true,consecutive_failures:0,pending_count:0},
      {task_id:'failed',status:'error',enabled:true,consecutive_failures:1,pending_count:0},
    ]}}}));
    await page.route('**/api/v1/remotes/credential-expiry', route => route.fulfill({json:{data:[]}}));
    await page.evaluate(()=>window.renderOverview());
    await page.getByText('今日同步', {exact:true}).waitFor();
    await page.getByText('任务运行', {exact:true}).waitFor();
    await page.getByText('需要处理', {exact:true}).waitFor();
    assert.equal(await page.getByText('同步任务队列', {exact:true}).count(), 0);
    assert.equal(await page.getByText(/13 \/ 40 个文件/).count(), 0);
    await page.screenshot({path:'/tmp/provider-overview-'+width+'.png',fullPage:true});
    await page.evaluate(()=>window.renderEmptyOverview());
    await page.getByText('当前没有需要处理的事项',{exact:true}).waitFor();
    if(width===1100) await page.screenshot({path:'/tmp/115sync-overview-empty.jpg',quality:80});
    assert.equal(await page.locator('.cs-overview-task-bar').count(),0);
    await page.route('**/api/v1/remotes', route => route.fulfill({json:{data:[
      {id:'115',name:'测试 115 网盘',driver:'pan115',status:'ready',config:{},last_error:'',proxy_url:'direct',polling_interval_sec:86400,rate_limit_qps:1.5},
    ]}}));
    await page.route('**/api/v1/system/stats', route => route.fulfill({json:{data:{today_by_remote:{
      '115':{uploaded_cnt:128,downloaded_cnt:12,bytes_up:17700000000,bytes_down:900000000},
    }}}}));
    await page.route('**/api/v1/system/pending', route => route.fulfill({json:{data:{count:1,items:[
      {id:'example',kind:'conflicts',remote_id:'115',title:'有 2 个文件冲突待处理',message:'照片归档中存在两端均已修改的文件。'},
    ]}}}));
    await page.route('**/api/v1/tasks', route => route.fulfill({json:{data:[
      {id:'batch',remote_id:'115',local_path:'/vol00/影视仓库/归档/非常长的中文目录名称测试',remote_path:'/NAS 备份/FNOS/影视仓库/归档',status:'running',
        mode:'bidirectional',enabled:true,last_error:'',ignore_rules:[]},
      {id:'idle',remote_id:'115',local_path:'/vol/complete',remote_path:'/NAS/complete',status:'idle',
        mode:'mirror_upload',enabled:true,last_error:'',ignore_rules:[],last_sync_at:1797667200,last_scan:{
          started_at:'2026-12-19T08:30:00Z',
          local:{dirs:3,files:20,done:true,finished_at:'2026-12-19T08:31:00Z'},
          remote:{dirs:2,files:18,done:true,finished_at:'2026-12-19T08:32:00Z'},
        }},
    ]}}));
    await page.route('**/api/v1/transfers/active', route => route.fulfill({json:{data:{
      scan_progress:{batch:{started_at:'2026-12-20T08:30:00Z',
        local:{dirs:531,files:6891,done:true,finished_at:'2026-12-20T08:31:00Z'},
        remote:{dirs:532,files:6892,done:true,finished_at:'2026-12-20T08:32:00Z'},
      }},
    }}}));
    await page.routeWebSocket('**/api/v1/ws', socket => socket.send(JSON.stringify({
      type:'transfer.snapshot', payload:{
      upload_bps:0,download_bps:0,
      transfers:[{task_id:'batch',rel_path:'示例/当前文件.mkv',direction:'upload',bytes_done:90,bytes_total:100,speed_bps:0}],
      task_progress:[
        {task_id:'batch',direction:'upload',files_done:12,files_total:60,bytes_done:1200,bytes_total:6000},
        {task_id:'batch',direction:'download',files_done:8,files_total:40,bytes_done:800,bytes_total:4000},
      ],
    }})));
    await page.route('**/api/v1/logs/search**', route => route.fulfill({json:{data:{items:[
      {id:1,task_id:'batch',action_type:'upload',rel_path:'影视仓库/归档/非常长的中文文件名称测试/样片.mp4',bytes:2097152,duration_ms:832,status:'ok',error_msg:'',created_at:1797667200},
      {id:2,task_id:'idle',action_type:'download',rel_path:'照片/家庭相册/IMG_1201.jpg',bytes:426524,duration_ms:246,status:'ok',error_msg:'',created_at:1797667100},
      {id:3,task_id:'batch',action_type:'upload',rel_path:'文档/备份.zip',bytes:8192,duration_ms:1000,status:'failed',error_msg:'云端请求超时',created_at:1797667000},
    ],total:3,has_more:false,next_before_id:0}}}));
    await page.route('**/api/v1/conflicts**', route => route.fulfill({json:{data:[]}}));
    await page.route('**/api/v1/system/settings', route=>route.fulfill({json:{data:{}}}));
    await page.route('**/api/v1/system/info', route=>route.fulfill({json:{data:{
      version:'0.32.3-40',uptime_sec:60,os:'linux',arch:'amd64',go_version:'go',db:{file_size_bytes:1024,journal_mode:'wal'},fnos:{authorized_roots:['/vol']},
    }}}));
    await page.goto('http://127.0.0.1:5176/');
    const dashboard = page.locator('.cs-daily');
    const contrast = (bg, fg) => {
      const lum = color => {
        const channels=color.match(/\d+(?:\.\d+)?/g).slice(0,3).map(v=>+v/255).map(v=>v<=.04045?v/12.92:((v+.055)/1.055)**2.4);
        return .2126*channels[0]+.7152*channels[1]+.0722*channels[2];
      };
      const a=lum(bg),b=lum(fg);
      return (Math.max(a,b)+.05)/(Math.min(a,b)+.05);
    };

    await dashboard.locator('strong').filter({hasText:'140'}).waitFor();
    const assertDailyPalette=async theme=>{
      const palette=await dashboard.evaluate(n=>({
        bg:getComputedStyle(n).backgroundColor,
        fg:getComputedStyle(n).color,
      }));
      assert.equal(palette.bg,theme==='light'?'rgb(241, 230, 215)':'rgb(69, 57, 47)');
      assert.ok(contrast(palette.bg,palette.fg)>=4.5,JSON.stringify(palette));
    };
    await page.emulateMedia({colorScheme:'light'});
    await page.locator('html[data-theme="light"]').waitFor();
    await assertDailyPalette('light');
    await dashboard.getByRole('button',{name:'流量'}).click();
    assert.match(await dashboard.locator('strong').innerText(), /GB/);
    await dashboard.getByRole('button',{name:'文件'}).click();
    assert.equal(await dashboard.locator('strong').innerText(), '140');
    if (width >= 800) {
      const nav = page.getByRole('navigation', {name:'连接导航'});
      await nav.getByRole('button', {name:/连接总览/}).waitFor();
      // Default FNOS client area: inventory, sidebar menu and footer must be fully visible.
      const compactSidebar = page.locator('.cs-sidebar');
      const sidebarBounds = await compactSidebar.boundingBox();
      const scrollBounds = await compactSidebar.locator('.cs-sidebar-scroll').boundingBox();
      const bounds = await compactSidebar.locator('.cs-console-nav button, .cs-sidebar-footer-v2 button').evaluateAll(nodes=>nodes.map(n=>{
        const r=n.getBoundingClientRect();return {top:r.top,bottom:r.bottom};
      }));
      assert.equal(bounds.length,8);
      assert.ok(bounds.every(r=>r.top>=sidebarBounds.y && r.bottom<=scrollBounds.y+scrollBounds.height+1), JSON.stringify({width,bounds,scrollBounds}));
      assert.equal(await compactSidebar.locator('.cs-sidebar-version').count(),0);
      assert.equal(await compactSidebar.getByRole('button',{name:'全局操作'}).count(),0);
      for(const name of ['创建新连接','移除连接','恢复全部连接','暂停全部连接']){
        const button=compactSidebar.getByRole('button',{name,exact:true});
        assert.equal((await button.innerText()).trim(),'');
        assert.ok((await button.boundingBox()).width<=44);
      }
      const cards=await page.locator('.cs-overview-summary > section').evaluateAll(nodes=>nodes.map(n=>({top:n.getBoundingClientRect().top,bottom:n.getBoundingClientRect().bottom,left:n.getBoundingClientRect().left,right:n.getBoundingClientRect().right})));
      assert.ok(Math.abs(cards[0].top-cards[1].top)<=2,JSON.stringify(cards));
      assert.equal(cards.length,3);
      assert.ok(cards[0].right<=cards[1].left && cards[0].right<=cards[2].left && cards[1].bottom<=cards[2].top && cards.every(r=>r.bottom<=page.viewportSize().height),JSON.stringify(cards));
      await page.getByText('有 2 个文件冲突待处理',{exact:true}).waitFor();
      const pendingBounds=await page.locator('.cs-issues').boundingBox();
      assert.ok(pendingBounds.y+pendingBounds.height<=page.viewportSize().height,JSON.stringify(pendingBounds));
      if(width===1100){
        await page.screenshot({path:'/tmp/115sync-default-window.jpg',quality:90});
        await compactSidebar.getByRole('button',{name:'全局设置',exact:true}).click();
        const about=page.getByRole('tab',{name:/关于/});
        await about.click();
        await page.getByText('v0.32.3-40',{exact:true}).waitFor();
        await page.getByRole('button',{name:'版本与更新',exact:true}).waitFor();
        await page.waitForTimeout(350);
        await page.screenshot({path:'/tmp/115sync-about.jpg',quality:85});
        await page.getByRole('button',{name:'取消',exact:true}).filter({visible:true}).click();
        await about.waitFor({state:'hidden'});
      }
      if (width === 1280) {
        await page.getByText('有 2 个文件冲突待处理', {exact:true}).waitFor();
        await page.screenshot({path:'/tmp/115sync-overview.jpg',quality:78});
      }
      await nav.getByRole('button', {name:/任务列表/}).click();
      await page.getByRole('heading', {name:'任务列表', exact:true}).waitFor();
      await page.getByText('20 / 100 个文件', {exact:true}).waitFor();
      assert.equal(await page.getByText('示例/当前文件.mkv', {exact:true}).count(), 0);
      await page.locator('time[datetime="2026-12-19T08:31:00Z"]').waitFor();
      await page.locator('time[datetime="2026-12-19T08:32:00Z"]').waitFor();
      assert.equal(await page.getByRole('button', {name:'新建任务',exact:true}).count(), 1);
      assert.equal(await nav.getByRole('button', {name:/任务列表/}).getAttribute('aria-current'), 'page');
      if (width === 1100 || width === 1280) {
        await page.waitForTimeout(350);
        await page.screenshot({path:'/tmp/115sync-tasks-'+width+'.jpg',quality:82});
        await page.getByRole('button', {name:'查看实时活动与传输状态'}).filter({visible:true}).click();
        await page.getByText('正在传输', {exact:true}).waitFor();
        if(width===1100) { await page.waitForTimeout(110); await page.screenshot({path:'/tmp/115sync-activity-middle.jpg',quality:80}); }
        assert.equal(await page.getByText('最近同步记录', {exact:true}).count(), 0);
        await page.waitForTimeout(420);
        await page.screenshot({path:'/tmp/115sync-activity-'+width+'.jpg',quality:78});
        await page.keyboard.press('Escape');
        await page.getByText('正在传输',{exact:true}).waitFor({state:'hidden'});
        assert.equal(await page.evaluate(()=>document.activeElement?.getAttribute('aria-label')),'查看实时活动与传输状态');
      }
      const sidebar = page.locator('.cs-sidebar');
      assert.deepEqual(await sidebar.locator('.cs-sidebar-list, .cs-sidebar-top-actions, .cs-console-nav, .cs-sidebar-footer').evaluateAll(
        (items) => items.map((item) => item.classList[0]),
      ), ['cs-sidebar-list', 'cs-sidebar-top-actions', 'cs-console-nav', 'cs-sidebar-footer']);
      const footer = sidebar.locator('.cs-sidebar-footer-util');
      const [sideBox, footerBox] = await Promise.all([sidebar.boundingBox(), footer.boundingBox()]);
      assert.ok(Math.abs(sideBox.y + sideBox.height - footerBox.y - footerBox.height) <= 2);
      const menuBox = await footer.getByRole('button', {name:'恢复全部连接', exact:true}).boundingBox();
      assert.ok(menuBox.x - footerBox.x < 20);
      assert.equal(await page.getByRole('button', {name:'切换主题', exact:true}).count(), 0);
      for (const theme of ['dark', 'light']) {
        await page.emulateMedia({colorScheme:theme});
        await page.locator(`html[data-theme="${theme}"]`).waitFor();
      }
    } else {
      await page.locator('.cs-mobile-header').waitFor();
      await page.screenshot({path:'/tmp/115sync-mobile-overview.jpg',quality:82});
      assert.equal(await page.getByRole('navigation', {name:'连接导航'}).count(), 0);
    }
    const rail = page.locator(width < 800 ? '.cs-dock' : '.cs-console-nav');
    const go = name => rail.getByRole('button',{name}).click();
    if (width < 800) {
      await go(/任务/);
      await page.locator('.cs-task-board').first().waitFor();
      assert.ok(await rail.locator('button').evaluateAll(nodes=>nodes.every(n=>n.offsetHeight>=44)));
    }
    await page.getByText('20 / 100 个文件', {exact:true}).waitFor();
    await assertMilestoneAlignment(page, width+' running initial');
    await page.locator('.cs-task-board summary').first().click();
    assert.equal(await page.locator('.cs-task-board details[open]').count(),1);
    await page.locator('.cs-task-board summary').first().click();
    await page.emulateMedia({colorScheme:'dark', reducedMotion:'reduce'});
    await page.locator('html[data-theme="dark"]').waitFor();
    await page.locator('.cs-tabs-wrap > .semi-tabs > .semi-tabs-content').evaluate(el=>el.scrollTop=0);
    await assertMilestoneAlignment(page, width+' running dark');
    await page.screenshot({path:'/tmp/115sync-tasks-dark-'+width+'.jpg',quality:85});
    await go(/计划/);
    await page.locator('.cs-grid-7x24').first().waitFor();
    assert.equal(await page.locator('.cs-grid-cell').count(),168);
    await page.screenshot({path:'/tmp/115sync-schedule-'+width+'.jpg',quality:85});
    if(width===1100){
      await page.emulateMedia({colorScheme:'light'});
      await page.locator('html[data-theme="light"]').waitFor();
      await page.screenshot({path:'/tmp/115sync-schedule-light-1100.jpg',quality:82});
      await page.emulateMedia({colorScheme:'dark'});
      await page.locator('html[data-theme="dark"]').waitFor();
    }
    await go(/设置/);
    await page.locator('.cs-settings-actions').waitFor();
    if (width >= 800) {
      const assertSettingsFit=async()=>{
        const metrics=await page.locator('.cs-connection-settings').evaluate(n=>{
          const pane=n.closest('.semi-tabs-content');
          const bounds=pane.getBoundingClientRect();
          const cards=[...n.querySelectorAll('.cs-settings-grid > .semi-card, .cs-settings-actions')].map(el=>{
            const r=el.getBoundingClientRect();
            return {top:r.top,bottom:r.bottom,left:r.left,right:r.right};
          });
          return {top:bounds.top,bottom:bounds.bottom,left:bounds.left,right:bounds.right,scrollTop:pane.scrollTop,scrollHeight:pane.scrollHeight,clientHeight:pane.clientHeight,cards};
        });
        assert.equal(metrics.cards.length,5);
        assert.ok(metrics.cards.every(r=>r.top>=metrics.top-1 && r.bottom<=metrics.bottom+1 && r.left>=metrics.left-1 && r.right<=metrics.right+1),JSON.stringify({width,metrics}));
        assert.ok(metrics.scrollHeight<=metrics.clientHeight+2,JSON.stringify({width,metrics}));
        assert.equal(metrics.scrollTop,0);
      };
      for(const theme of ['light','dark']){
        await page.emulateMedia({colorScheme:theme,reducedMotion:'reduce'});
        await page.locator(`html[data-theme="${theme}"]`).waitFor();
        await assertSettingsFit();
        const palette=await rail.evaluate(n=>({
          bg:getComputedStyle(n.querySelector('.cs-nav-pill')).backgroundColor,
          fg:getComputedStyle(n.querySelector('[aria-current=page]')).color,
        }));
        assert.equal(palette.bg,theme==='light'?'rgb(223, 233, 243)':'rgb(48, 69, 90)');
        assert.ok(contrast(palette.bg,palette.fg)>=4.5, JSON.stringify(palette));
        await page.screenshot({path:'/tmp/115sync-settings-'+theme+'-'+width+'.jpg',quality:90});
      }
      await page.getByText('自定义代理',{exact:true}).click();
      await page.getByPlaceholder(/例如 http:/).fill('http://127.0.0.1:7890');
      await assertSettingsFit();
      await page.locator('.cs-settings-actions').getByText('重置',{exact:true}).click();
      await page.locator('.cs-settings-actions.has-changes').waitFor({state:'detached'});
    }
    const nameInput = page.getByPlaceholder('例如：115 家庭备份');
    await nameInput.fill('测试修改');
    await page.locator('.cs-settings-actions.has-changes').waitFor();
    await go(/历史/);
    await page.getByText('继续编辑',{exact:true}).click();
    assert.equal(await nameInput.inputValue(),'测试修改');
    await page.locator('.cs-settings-actions').getByText('重置',{exact:true}).click();
    await page.locator('.cs-settings-actions.has-changes').waitFor({state:'detached'});
    await page.screenshot({path:'/tmp/115sync-settings-'+width+'.jpg',quality:85});
    await go(/历史/);
    await page.locator('.cs-history-view').waitFor();
    await page.getByText('文档/备份.zip',{exact:true}).first().waitFor();
    const historySegment=page.getByRole('group',{name:'历史类型'});
    await historySegment.getByRole('button',{name:/冲突/}).click();
    assert.equal(await historySegment.getByRole('button',{name:/冲突/}).getAttribute('aria-pressed'),'true');
    await historySegment.getByRole('button',{name:/历史/}).click();
    await page.getByText('文档/备份.zip',{exact:true}).first().waitFor();
    await page.screenshot({path:'/tmp/115sync-history-'+width+'.jpg',quality:85});
    await go(/总览/);
    await dashboard.waitFor();
    await assertDailyPalette('dark');
    if(width===1100 || width===390) await page.screenshot({path:'/tmp/115sync-overview-dark-'+width+'.jpg',quality:82});
    assert.equal(await rail.locator('.cs-nav-pill').evaluate(n=>n.getAnimations().length),0);
    assert.equal(await page.locator('.cs-tabs-wrap > .semi-tabs > .semi-tabs-content').evaluate(n=>n.getAnimations().length),0);
    await page.emulateMedia({colorScheme:'light', reducedMotion:'no-preference'});
    // Verify both forward and backward menu selections enter from the same edge.
    // Record WAAPI keyframes at invocation so the assertion is independent of render timing.
    await page.evaluate(()=>{
      window.paneTransitions=[];
      const animate=Element.prototype.animate;
      Element.prototype.animate=function(keyframes, options){
        if(this.classList.contains('semi-tabs-content') && this.closest('.cs-tabs-wrap')){
          window.paneTransitions.push({from:keyframes[0].transform,to:keyframes[keyframes.length-1].transform,duration:options.duration});
        }
        return animate.call(this,keyframes,options);
      };
    });
    for(const [i,label] of [/任务/,/历史/,/计划/,/设置/,/计划/,/历史/,/任务/,/总览/].entries()){
      await go(label);
      await page.waitForFunction(count=>window.paneTransitions.length===count,i+1);
      if(width===1100 && i===0) {
        await page.waitForTimeout(65);
        await page.screenshot({path:'/tmp/115sync-navigation-middle.jpg',quality:80});
        const opacity=await page.locator('.cs-tabs-wrap [role=tabpanel]:visible').evaluate(n=>{
          let total=1; for(let current=n;current;current=current.parentElement) total*=Number(getComputedStyle(current).opacity); return total;
        });
        assert.ok(opacity>=.75, 'Navigation content must remain visible: '+opacity);
      }
      const transition=await page.evaluate(()=>window.paneTransitions.at(-1));
      assert.deepEqual(transition,{from:'translateX(10px)',to:'none',duration:width<800?340:235});
    }
    await rail.locator('button').evaluateAll(nodes=>{nodes[1].click();nodes[3].click();nodes[0].click()});
    await page.waitForTimeout(450);
    assert.match(await rail.locator('[aria-current=page]').innerText(),/总览/);
    await dashboard.waitFor();
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    await page.screenshot({path:'/tmp/provider-console-'+width+'.png',fullPage:true});
    // Cold reopen the app while a task is still running; the websocket sends
    // the persisted transfer snapshot again, as on a window reopen.
    await page.reload();
    await rail.waitFor();
    if(await rail.locator('[aria-current=page]').innerText().then(t=>!/任务/.test(t))) await go(/任务/);
    await page.getByText('20 / 100 个文件',{exact:true}).waitFor();
    await assertMilestoneAlignment(page, width+' running after reload');
    await page.screenshot({path:'/tmp/115sync-milestones-reopened-'+width+'.jpg',quality:90});
    assert.deepEqual(errors,[]);
    await page.close();
  }
} finally {
  await browser.close();
  await server.close();
  await unlink('picker.html');
}
