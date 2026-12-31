import test from "node:test";
import assert from "node:assert/strict";
import {createHash,generateKeyPairSync,verify} from "node:crypto";
import {execFileSync} from "node:child_process";
import {mkdtempSync,mkdirSync,readFileSync,writeFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {internalKey} from "./update-key.mjs";

test("sign a local fixture only with its own release key and exact files", t=>{
 const root=mkdtempSync(join(tmpdir(),"nfm-feed-"));
 t.after(()=>rmSync(root,{recursive:true,force:true}));
 const dir=join(root,".config","nfm-media-worker","keys");
 mkdirSync(dir,{recursive:true,mode:0o700});
 const {publicKey,privateKey}=generateKeyPairSync("ed25519");
 const signingKey=publicKey.export({format:"jwk"}).x;
 writeFileSync(join(dir,"release-ed25519.pem"),privateKey.export({format:"pem",type:"pkcs8"}),{mode:0o600});
 const notes=JSON.parse(readFileSync(new URL("release-notes.json",import.meta.url)));
 const file=["NFM-Media-Worker",notes.version,"b"+notes.build,"linux-amd64"].join("-")+".tar.gz";
 const asset={file,sizeBytes:4,sha256:createHash("sha256").update("test").digest("hex")};
 const manifest={...notes,...asset,channel:"release",signingKey,platform:"linux-amd64",install:asset};
 const raw=JSON.stringify(manifest);
 writeFileSync(join(root,"latest.json"),raw);
 writeFileSync(join(root,file),"test");
 writeFileSync(join(root,"SHA256SUMS.txt"),"");
 const run=(key)=>execFileSync(process.execPath,[fileURLToPath(new URL("sign-update.mjs",import.meta.url)),"release",root],
   {env:{HOME:root,NFM_RELEASE_UPDATE_PUBLIC_KEY:key},stdio:"pipe"});
 assert.throws(()=>run(internalKey));
 assert.throws(()=>run(""));
 run(signingKey);
 assert.ok(verify(null,Buffer.from(raw),publicKey,readFileSync(join(root,"latest.json.sig"))));
 writeFileSync(join(root,file),"edit");
 assert.throws(()=>run(signingKey));
});
