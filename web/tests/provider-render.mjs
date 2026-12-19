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
    import Picker from '/src/components/wizard/ProviderPickerWall.tsx';
    import '/src/styles.css';
    const root=createRoot(document.querySelector('#picker'));
    function draw(selectedDriver){root.render(React.createElement(QueryClientProvider,{client},React.createElement(Picker,{selectedDriver,onSelectDriver:draw})))}
    draw(null)
  </script>`,{flag:"wx"});
await server.listen();
const browser=await chromium.launch();
try {
  for (const width of [390,1280]) {
    const page=await browser.newPage({viewport:{width,height:844}});
    const errors=[];
    page.on('pageerror', error=>errors.push(error.message));
    await page.goto('http://127.0.0.1:5176/picker.html');
    await page.locator('.os-provider').filter({hasText:'115'}).first().click({timeout:20000});
    await page.locator('[role=note]').waitFor();
    for (const theme of ['light','dark']) {
      await page.evaluate(t=>document.body.setAttribute('theme-mode',t),theme);
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
      await page.screenshot({path:'/tmp/provider-'+width+'-'+theme+'.png',fullPage:true});
      console.log('115 picker rendered',width,theme);
    }
    assert.deepEqual(errors,[]);
    await page.close();
  }
} finally {
  await browser.close();
  await server.close();
  await unlink('picker.html');
}
