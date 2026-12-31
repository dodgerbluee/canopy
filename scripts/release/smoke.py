#!/usr/bin/env python3
"""Exercise the release image in disposable volumes/project/storage.
Requires the local canopy-release-test:smoke image.
Never connects to the development database or reuses its credentials.
"""
import http.cookiejar
from html.parser import HTMLParser
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import ssl
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

root = Path(__file__).resolve().parents[2]
project = 'canopy-release-' + secrets.token_hex(5)
temp = Path(tempfile.mkdtemp(prefix=project+'-')).resolve()
password = secrets.token_urlsafe(24)
database_password = secrets.token_hex(24)
(temp/'owner-password').write_text(password)
os.chmod(temp/'owner-password',0o600)

def port():
    with socket.socket() as listener:
        listener.bind(('127.0.0.1',0))
        return listener.getsockname()[1]

http_port, https_port = port(), port()
base = f'http://localhost:{http_port}'
config = temp/'.env'
config.write_text(f'''CANOPY_IMAGE_PREFIX=canopy-release-test
CANOPY_VERSION=smoke
CANOPY_PORT={http_port}
CANOPY_INITIAL_PASSWORD={password}
CANOPY_PUBLIC_URL={base}
POSTGRES_PASSWORD={database_password}
HTTP_PORT={http_port}
HTTPS_PORT={https_port}
''')
os.chmod(config,0o600)
compose = ['docker','compose','-p',project,'--env-file',str(config),'-f',str(root/'deploy/compose.yaml')]

def dc(*args):
    result = subprocess.run(compose+list(args),cwd=root,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
    if result.returncode:
        detail=(result.stdout+result.stderr).decode(errors='replace').replace(database_password,'[redacted]').replace(password,'[redacted]')
        raise RuntimeError('Compose operation failed: '+args[0]+'\n'+detail[-4000:])
    return result.stdout

cookies = http.cookiejar.CookieJar()
client = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cookies))
csrf = ''

def request(path, data=None, method=None, content_type='application/json'):
    headers={'Content-Type':content_type,'Origin':base}
    if csrf: headers['X-CSRF-Token']=csrf
    if isinstance(data,dict):data=json.dumps(data).encode()
    req=urllib.request.Request(base+path,data=data,headers=headers,method=method)
    with client.open(req,timeout=15) as response:
        return response.read()

def gql(query,variables=None,field=None):
    result=json.loads(request('/api/graphql',{'query':query,'variables':variables or {}}))
    if result.get('errors'):raise RuntimeError('GraphQL error during release smoke')
    value=result['data']
    if field:
        value=value[field]
        if value.get('problems'):raise RuntimeError('Application refused release smoke mutation: '+field)
    return value

def in_app(script):
    return dc('exec','-T','canopy','/bin/bash','-c',script).decode()

def check_client_address():
    """The bundled web server decides who a request is from; try it with made-up headers."""
    seen=lambda trusted,headers: in_app(f'''
        cd "$(mktemp -d)"
        export XDG_DATA_HOME=$PWD XDG_CONFIG_HOME=$PWD
        printf '%s\\n' '{{' 'admin off' '}}' 'http://127.0.0.1:8098 {{' \\
          'respond "{{header.X-Canopy-Client-IP}} {{header.X-Canopy-Peer-IP}} {{header.X-Forwarded-Proto}}"' '}}' > echo
        caddy run --config echo --adapter caddyfile 2>/dev/null & one=$!
        CANOPY_TRUSTED_PROXY='{trusted}' CANOPY_SITE=http://:8099 CANOPY_API_UPSTREAM=127.0.0.1:8098 \\
          caddy run --config /etc/caddy/Caddyfile --adapter caddyfile 2>/dev/null & two=$!
        for _ in $(seq 50); do
          wget -q -O /dev/null http://127.0.0.1:8099/healthz && break; sleep .1
        done
        wget -q -O - {' '.join(f"--header '{h}'" for h in headers)} http://127.0.0.1:8099/api/x
        kill $one $two; wait''').strip()
    forged=['X-Forwarded-For: 203.0.113.9','X-Canopy-Client-IP: 203.0.113.8','X-Canopy-Peer-IP: 203.0.113.7']
    for trusted,headers,expected in (
        ('',forged,'127.0.0.1 127.0.0.1 http'),
        ('10.9.8.7',forged,'127.0.0.1 127.0.0.1 http'),
        ('',['X-Forwarded-Proto: https'],'127.0.0.1 127.0.0.1 https'),
        ('',['X-Forwarded-Proto: gopher'],'127.0.0.1 127.0.0.1 http'),
        ('127.0.0.1 10.9.8.7',forged,'203.0.113.9 127.0.0.1 http'),
        ('127.0.0.1',['X-Forwarded-For: 203.0.113.1, 203.0.113.9'],'203.0.113.9 127.0.0.1 http'),
    ):
        got=seen(trusted,headers)
        if got!=expected:raise RuntimeError(f'Trusting {trusted!r}, {headers} was seen as {got!r}, not {expected!r}')

def check_sign_in_limit():
    """Guess at one account from many made-up addresses, with a junk flood between."""
    guess=lambda name,count:in_app(f'''for i in $(seq {count}); do
        wget -S -q -O /dev/null --header 'Content-Type: application/json' --header "X-Forwarded-For: 198.18.0.$i" \\
          --post-data '{{"username":"{name}","password":"nope-nope-1"}}' http://127.0.0.1/api/auth/login 2>&1 | awk '/HTTP\\//{{print $2}}'
    done''').split()
    assert guess('smoke-one',12)==['401']*10+['429']*2
    in_app('''exec 3<>/dev/tcp/127.0.0.1/80
        for i in $(seq 10100); do
          printf 'POST /api/auth/login HTTP/1.1\\r\\nHost: x\\r\\nContent-Type: application/json\\r\\nX-Forwarded-For: 100.70.%d.%d\\r\\nContent-Length: 1\\r\\n\\r\\nx' $((i/250)) $((i%250))
        done >&3 & cat <&3 >/dev/null & sleep 20; kill %1 %2 2>/dev/null; true''')
    assert guess('smoke-one',3)==['429']*3
    # Everyone may share this address, and it is used up. The owner still gets in.
    session=json.loads(request('/api/auth/login',{'password':password}))
    return session['csrfToken']

# Some people keep the database's folder and their Compose file inside Canopy's.
# Starting must hand over Canopy's own files from root, and nothing else.
storage_files='''cd /var/lib/canopy
    media=0a1b2c3d-0000-4000-8000-000000000001
'''
def seed_storage():
    dc('run','--rm','--no-deps','-T','--entrypoint','/bin/bash','canopy','-ec',storage_files+'''
        umask 077; mkdir -p db/base other keys .private .staged backups
        echo 17 > db/PG_VERSION; echo x > db/base/1; echo x > "db/$media"; chown -R 999:999 db
        echo x > docker-compose.yml; echo x > .env; chown 1000:1000 docker-compose.yml .env
        echo x > other/file; echo x > notes.txt; echo x > backups/mine.zip; ln -s notes.txt "${media%1}2"
        echo x > "$media"; echo x > ".staged/$media.part"; echo x > backups/before-upgrade-x.dump
        head -c 32 /dev/urandom > keys/oidc.key''')
def check_storage_owners():
    owners=in_app(storage_files+'''stat -c '%u:%a %n' db db/PG_VERSION db/base/1 "db/$media" docker-compose.yml .env \\
        other other/file notes.txt backups/mine.zip "${media%1}2" \\
        . "$media" .staged ".staged/$media.part" keys keys/oidc.key .private backups backups/before-upgrade-x.dump''')
    got=[line.split(':')[0] for line in owners.splitlines()]
    expected=['999']*4+['1000']*2+['0']*5+['10001']*9
    if got!=expected:raise RuntimeError('Startup left the storage folder with the wrong owners:\n'+owners)
    assert '999:700 db\n' in owners and '1000:600 .env\n' in owners

try:
    dc('config','-q')
    services=json.loads(dc('config','--format','json'))['services']
    assert set(services) == {'canopy','postgres'}
    assert all(v['type']=='volume' and v['target']=='/var/lib/canopy' for v in services['canopy']['volumes'])
    seed_storage()
    dc('up','-d','--wait','--wait-timeout','180')
    check_storage_owners()
    assert dc('exec','-T','canopy','/bin/sh','-ec','test ! -e /var/run/docker.sock; if command -v docker; then exit 1; fi; id -u canopy').strip()==b'10001'
    # Anonymous session errors must be API JSON/status, not the SPA fallback.
    session=json.loads(request('/api/auth/login',{'password':password}))
    csrf=session['csrfToken']
    html=request('/plants/smoke/gallery').decode()
    assert '<app-root' in html
    class IconLinks(HTMLParser):
        def __init__(self): super().__init__(); self.icons=[]
        def handle_starttag(self, tag, attributes):
            attributes=dict(attributes)
            if tag=='link' and 'icon' in attributes.get('rel',''):
                self.icons.append(attributes)
    head=IconLinks(); head.feed(html)
    assert {icon['rel'] for icon in head.icons} == {'icon','apple-touch-icon','mask-icon'}
    assert any(icon.get('type')=='image/png' and icon.get('sizes')=='32x32' for icon in head.icons)
    for icon in head.icons:
        assert icon['href'].startswith('/icons/')
        content=request(icon['href'])
        assert not content.startswith(b'<!doctype') and len(content)>100
    try:
        request('/icons/missing.ico')
        raise RuntimeError('Missing favicon returned the SPA instead of 404')
    except urllib.error.HTTPError as error:
        assert error.code==404
    assert request('/readyz')
    try:
        request('/mcp')
        raise RuntimeError('MCP accepted an unauthenticated request')
    except urllib.error.HTTPError as error:
        assert error.code==401
    plant=gql('mutation($input:CreatePlantInput!){createPlant(input:$input){plant{id} problems{code}}}',{'input':{'name':'Release smoke lemon','type':'INDIVIDUAL','category':'CITRUS'}},'createPlant')['plant']['id']
    original=(root/'server/internal/media/photodate/testdata/android.jpg').read_bytes()
    asset=gql('mutation($input:ReserveUploadInput!){reserveUpload(input:$input){asset{id} problems{code}}}',{'input':{'purpose':'PHOTO','filename':'android.jpg','claimedBytes':len(original)}},'reserveUpload')['asset']['id']
    receipt=json.loads(request('/api/uploads/'+asset,original,'PUT','image/jpeg'))
    gql('mutation($input:FinalizeUploadInput!){finalizeUpload(input:$input){asset{id state} problems{code}}}',{'input':{'assetId':asset,'sha256':receipt['sha256']}},'finalizeUpload')
    deadline=time.monotonic()+150
    while True:
        pending=gql('{pendingUploads(first:25){items{id state}}}')['pendingUploads']['items']
        mine=next((a for a in pending if a['id']==asset),None)
        if mine is None:break
        if mine['state']=='FAILED':raise RuntimeError('Release worker image processing failed')
        if time.monotonic()>deadline:raise RuntimeError('Release worker did not finish the queued image')
        time.sleep(1)
    photo=gql('mutation($input:AttachPhotoInput!){attachPhoto(input:$input){photo{id dateSource takenAt} problems{code}}}',{'input':{'plantId':plant,'assetId':asset,'dateSource':'UPLOAD_FALLBACK','preferCaptureDate':True,'timezone':'America/Chicago','viewpoint':'WHOLE'}},'attachPhoto')['photo']
    assert photo['dateSource']=='EXIF' and photo['takenAt']
    preview=request('/api/media/'+asset+'/thumb')
    assert preview.startswith(b'\xff\xd8')
    container_id=dc('ps','-q','canopy').decode().strip()
    dc('exec','-T','canopy','/bin/bash','-ec', 'for file in /proc/[0-9]*/comm; do read -r name < "$file" || continue; if [ "$name" = worker ]; then pid=${file%/comm}; kill -TERM "${pid##*/}"; break; fi; done')
    deadline=time.monotonic()+90
    stable=0
    while stable<2:
        state=json.loads(subprocess.check_output(['docker','inspect','--format','{{json .}}',container_id]))
        count=state['RestartCount']
        if count>1:raise RuntimeError('Bundled app is repeatedly restarting')
        if count==1 and state['State'].get('Health',{}).get('Status')=='healthy':
            try:
                if stable==0:
                    session=json.loads(request('/api/auth/login',{'password':password}));csrf=session['csrfToken']
                assert request('/api/media/'+asset+'/thumb').startswith(b'\xff\xd8')
                stable+=1
            except (OSError,urllib.error.URLError):stable=0
        if time.monotonic()>deadline:raise RuntimeError('Bundled worker failure was not recovered')
        time.sleep(1)
    check_storage_owners()
    check_client_address()
    csrf=check_sign_in_limit()
    result={'compose':True,'otherFilesKeepTheirOwner':True,'clientAddressNotChosenByClient':True,'signInLimitSurvivesFlood':True,'twoServices':True,'noDockerSocketOrHostMounts':True,'faviconAssetsAnd404':True,'bundledFrontendAPIWorker':True,'ownerLogin':True,'spaDeepLink':True,'mcpRequiresCredential':True,'queuedPhotoProcessed':True,'originalCaptureDate':True,'privateDerivative':True,'supervisedRestart':True,'bootstrapSurvivesRestart':True}
    report=Path(os.environ.get('CANOPY_RELEASE_SMOKE_REPORT',str(root/'.artifacts/agents/DEP02/smoke.json')))
    report.parent.mkdir(parents=True,exist_ok=True);report.write_text(json.dumps(result,indent=2)+'\n')
    print(json.dumps(result))
except Exception:
    try:
        logs=dc('logs','--no-color','--tail','80','canopy').decode(errors='replace')
        print(logs.replace(database_password,'[redacted]').replace(password,'[redacted]'))
    except Exception:pass
    raise
finally:
    try: dc('down','-v','--remove-orphans','--timeout','30')
    finally:
        shutil.rmtree(temp)
