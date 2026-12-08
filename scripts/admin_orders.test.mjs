import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

test('order details escape stored customer and product HTML', () => {
  const content = {innerHTML:''};
  const context = vm.createContext({adminPath:path=>path,requireAuth(){}, window:{matchMedia:()=>({matches:false})}, document:{addEventListener(){},getElementById:id => id==='orderDetailDialog' ? {showModal(){}} : id==='orderDetailContent' ? content : null}});
  vm.runInContext(readFileSync(new URL('../public/admin/orders.js',import.meta.url),'utf8'),context);
  context.order = {orderCode:'<img src=x onerror=alert(1)>',userPhone:'<svg onload=alert(1)>',address:{title:'<b>title</b>',fullText:'<img src=x>',note:'<script>alert(1)</script>'},items:[{name:'<iframe src=x>',quantity:1,price:1}],totalPrice:1};
  vm.runInContext('openDetail(order)',context);
  assert.doesNotMatch(content.innerHTML,/<(?:img|svg|script|iframe|b)>?/i);
  assert.match(content.innerHTML,/&lt;img/);
  assert.match(content.innerHTML,/&lt;script/);
});

test('central confirmed status is selected despite legacy approved alias', () => {
  const node = () => ({children:[],appendChild(child){this.children.push(child);},append(...children){this.children.push(...children);},addEventListener(){}});
  const context = vm.createContext({adminPath:path=>path,requireAuth(){},window:{matchMedia:()=>({matches:false})},document:{addEventListener(){},createElement:node}});
  vm.runInContext(readFileSync(new URL('../public/admin/orders.js',import.meta.url),'utf8'),context);
  const controls=vm.runInContext('orderActions("id","approved",{erpOrderId:"central-id",erpStatus:"confirmed"})',context);
  assert.equal(controls.children[1].children.find(option=>option.selected)?.value,'confirmed');
});
