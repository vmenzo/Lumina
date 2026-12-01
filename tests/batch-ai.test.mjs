import assert from 'node:assert/strict';
import test from 'node:test';
import { runBatchAI, MAX_BATCH_AI } from '../apps/web/src/lib/batch-ai.ts';

const item = (id, status = 'pending') => ({id, name:`image-${id}.png`, status});

test('batch runs sequentially, skips analyzed images, continues after individual failures', async () => {
 const calls=[];const updates=[];const successes=[];
 let active=0;let maximum=0;
 const results=await runBatchAI([item(1),item(2,'skipped'),item(3),item(4)],async(id)=>{
  calls.push(id);active++;maximum=Math.max(maximum,active);
  await Promise.resolve();active--;
  if(id===3)throw new Error('provider rejected image');
  return {id};
 },{isCancelled:()=>false,onUpdate:i=>updates.push(i),onSuccess:r=>successes.push(r.id)});
 assert.equal(maximum,1);
 assert.deepEqual(calls,[1,3,4]);
 assert.deepEqual(successes,[1,4]);
 assert.deepEqual(results.map(i=>i.status),['success','skipped','failed','success']);
 assert.equal(results[2].message,'provider rejected image');
 assert.equal(updates.filter(i=>i.status==='analyzing').length,3);
});

test('cancel waits for active image and never sends queued calls', async () => {
 let cancelled=false;const calls=[];
 const results=await runBatchAI([item(1),item(2),item(3)],async(id)=>{
  calls.push(id);cancelled=true;return{id};
 },{isCancelled:()=>cancelled,onUpdate:()=>{},onSuccess:()=>{}});
 assert.deepEqual(calls,[1]);
 assert.deepEqual(results.map(i=>i.status),['success','cancelled','cancelled']);
});

test('disabled AI stops remaining calls and leaves clear unexecuted results', async () => {
 let calls=0;
 const failure=Object.assign(new Error('AI disabled'),{data:{code:'ai_disabled'},status:409});
 const results=await runBatchAI([item(1),item(2)],async()=>{calls++;throw failure;},{isCancelled:()=>false,onUpdate:()=>{},onSuccess:()=>{}});
 assert.equal(calls,1);
 assert.deepEqual(results.map(i=>i.status),['failed','cancelled']);
 assert.equal(results[1].message,'AI disabled');
});

test('retrying failed and cancelled entries does not rerun completed successes', async () => {
 const old=[item(1,'success'),item(2,'failed'),item(3,'cancelled'),item(4,'skipped')];
 const calls=[];
 const retry=old.filter(i=>i.status==='failed'||i.status==='cancelled').map(i=>({...i,status:'pending'}));
 const results=await runBatchAI(retry,async(id)=>{calls.push(id);return{id};},{isCancelled:()=>false,onUpdate:()=>{},onSuccess:()=>{}});
 assert.deepEqual(calls,[2,3]);
 assert.ok(results.every(i=>i.status==='success'));
});

test('batch size guard rejects before any model call', async () => {
 let calls=0;
 await assert.rejects(()=>runBatchAI(Array.from({length:MAX_BATCH_AI+1},(_,i)=>item(i)),async()=>{calls++;},{isCancelled:()=>false,onUpdate:()=>{},onSuccess:()=>{}}));
 assert.equal(calls,0);
});
