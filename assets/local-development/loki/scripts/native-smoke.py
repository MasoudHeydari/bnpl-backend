#!/usr/bin/env python3
"""Requires PyYAML + local Loki 3.6.8 and Alloy v1.22.0 binaries. Isolated host-file test."""
import os, re, subprocess, tempfile, time, urllib.request, socket
from pathlib import Path
import yaml
root=Path(__file__).resolve().parents[2]
loki=os.environ['LOKI_BIN']; alloy=os.environ['ALLOY_BIN']
def port():
    with socket.socket() as s: s.bind(('127.0.0.1',0)); return s.getsockname()[1]
with tempfile.TemporaryDirectory(prefix='loki-eight-') as tmp:
    work=Path(tmp); http,grpc,metrics=port(),port(),port()
    lc=yaml.safe_load((root/'loki/local-config.yaml').read_text())
    def replace(x):
        if isinstance(x,dict): return {k:replace(v) for k,v in x.items()}
        if isinstance(x,list): return [replace(v) for v in x]
        return x.replace('/loki',str(work/'data')) if isinstance(x,str) else x
    lc=replace(lc); lc['server'].update(http_listen_address='127.0.0.1',http_listen_port=http,grpc_listen_port=grpc)
    (work/'loki.yml').write_text(yaml.safe_dump(lc))
    # Use the actual shared pipeline but omit Docker discovery for this host-only test.
    config=(root/'alloy/config.alloy').read_text().split('// Trace pipeline.', 1)[0]
    config=re.sub(r'// Docker source: begin[^\n]*\n.*?// Docker source: end\n', '', config, flags=re.S)
    env=dict(os.environ)
    for name in ('identity','merchant','location','bnpl','document','financial-core','customer','notification'):
        service=name+'-service'; folder=work/service; folder.mkdir()
        key=name.upper().replace('-','_')
        env[key+'_LOG_DIR']=str(folder); env[key+'_LOG_SOURCE']='host'
        config=config.replace('/host-logs/'+service,str(folder))
    env['LOKI_PUSH_URL']=f'http://127.0.0.1:{http}/loki/api/v1/push'
    (work/'config.alloy').write_text(config)
    subprocess.run([alloy,'validate',str(work/'config.alloy')],env=env,check=True)
    subprocess.run([loki,'-config.file='+str(work/'loki.yml'),'-config.expand-env=true','-verify-config=true'],check=True)
    procs=[]; files=[]
    try:
        commands = [
            ('loki.yml', [loki,'-config.file='+str(work/'loki.yml'),'-config.expand-env=true']),
            ('config.alloy', [alloy,'run','--server.http.listen-addr=127.0.0.1:'+str(metrics),
                              '--storage.path='+str(work/'alloy-data'),str(work/'config.alloy')]),
        ]
        for cfg,command in commands:
            out=open(work/(cfg+'.stdout'),'w'); files.append(out)
            procs.append(subprocess.Popen(command,stdout=out,stderr=subprocess.STDOUT,env=env))
        base=f'http://127.0.0.1:{http}'
        for _ in range(100):
            if any(p.poll() is not None for p in procs): raise RuntimeError('native process exited')
            try:
                with urllib.request.urlopen(base+'/ready',timeout=1) as r:
                    if r.status==200: break
            except Exception: pass
            time.sleep(.5)
        else: raise RuntimeError('Loki readiness timeout')
        env['LOKI_URL']=base
        subprocess.run(['python3',str(root/'loki/scripts/verify-loki.py')],env=env,check=True)
        print('NATIVE_ALL_8_PASS (host pipeline; Docker/Grafana/Compose runtime not exercised)')
    finally:
        for proc in reversed(procs):
            proc.terminate()
            try: proc.wait(timeout=15)
            except subprocess.TimeoutExpired: proc.kill(); proc.wait()
        for f in files: f.close()
        for cfg in ['loki.yml','config.alloy']:
            text=(work/(cfg+'.stdout')).read_text()
            errors=[line for line in text.splitlines() if 'level=error' in line]
            if errors:
                from collections import Counter
                print(cfg, 'non-clean runtime log summary:', dict(Counter(line.split('msg=',1)[-1].split(' err',1)[0] for line in errors)))
