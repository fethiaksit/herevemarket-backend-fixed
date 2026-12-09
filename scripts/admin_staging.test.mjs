import test from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';

test('staging admin keeps API, redirects and token separate from production',()=>{
  const stored = new Map([['admin_token','production-token']]);
  const context=vm.createContext({document:{addEventListener(){},querySelector:()=>({content:'/staging'})},localStorage:{getItem:key=>stored.get(key),setItem:(key,value)=>stored.set(key,value),removeItem:key=>stored.delete(key)},window:{location:{replace(path){context.redirect=path;},pathname:'/staging/admin/login'}}});
  vm.runInContext(readFileSync(new URL('../public/admin/admin.js',import.meta.url),'utf8'),context);
  assert.equal(vm.runInContext('getToken()',context),undefined);
  assert.equal(vm.runInContext('adminPath("/admin/api/orders")',context),'/staging/admin/api/orders');
  assert.equal(vm.runInContext('adminPath("https://erp.example/image")',context),'https://erp.example/image');
  vm.runInContext('setToken("test-token");redirectToLogin()',context);
  assert.equal(stored.get('admin_token'),'production-token');
  assert.equal(stored.get('admin_token_staging'),'test-token');
  assert.equal(context.redirect,'/staging/admin/login');
});
