// Run after `npm --prefix relay run build:pwa`. Consumers need only the Go binary.
import { createHash } from 'node:crypto';
import { readdir, readFile, mkdir, writeFile, cp } from 'node:fs/promises';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
const root = dirname(dirname(fileURLToPath(import.meta.url)));
const output = join(root,'internal/relayserver/public');
const manifest = join(root,'internal/relayserver/assets.json');
async function files(dir) {
 const entries = await readdir(join(root,dir),{withFileTypes:true});
 const result = [];
 for(const e of entries.sort((a,b)=>a.name.localeCompare(b.name))) {
  const path=join(dir,e.name);
  if(e.isDirectory()) result.push(...await files(path));
  else if(!e.name.endsWith('.test.ts')) result.push(path);
 }
 return result;
}
async function digests(paths) {const out={};for(const p of paths)out[p]=createHash('sha256').update(await readFile(join(root,p))).digest('hex');return out;}
const paths=[...await files('relay/src'),...await files('relay/public'),'relay/package-lock.json','relay/scripts/version-shell.mjs','scripts/selfhost-assets.mjs'];
const sources=await digests(paths);
if(process.argv.includes('--check')) {
 const saved=JSON.parse(await readFile(manifest,'utf8'));
 if(JSON.stringify(saved.sources)!==JSON.stringify(sources))throw new Error('Embedded relay assets are stale. Run make selfhost-assets.');
 const current=await digests(await files('internal/relayserver/public'));
 if(JSON.stringify(saved.assets)!==JSON.stringify(current))throw new Error('Embedded relay asset bytes differ from their manifest. Run make selfhost-assets.');
 console.log('Embedded relay assets match sources and manifest.');
} else {
 await mkdir(output,{recursive:true});
 for(const path of await files('relay/dist')) {
  const target=join(output,relative('relay/dist',path));
  if(path.endsWith('.js')){
   // esbuild emits some dependency string/regex controls literally. Escape
   // these so checked-in bundles remain text to rg/git and the source gate.
   const text=(await readFile(join(root,path),'utf8')).replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g,c=>'\\x'+c.charCodeAt(0).toString(16).padStart(2,'0'));
   await writeFile(target,text);
  }else await cp(join(root,path),target,{force:true});
 }
 await writeFile(manifest,JSON.stringify({sources,assets:await digests(await files('internal/relayserver/public'))},null,2)+'\n');
}
