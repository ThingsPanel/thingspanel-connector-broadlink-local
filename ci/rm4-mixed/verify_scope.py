#!/usr/bin/env python3
import pathlib, sys
sys.path.insert(0,str(pathlib.Path(__file__).resolve().parent.parent/"rm4-v1410"))
from lab_api import *
import subprocess,re
admin,tenant=init()
e=next(i for i in api('GET','/api/v1/plugin/catalog',admin) if i['id']=='broadlink-local')
assert e['installation']['version']==sys.argv[1] and e['installation']['state']=='enabled'
# No logs of complete env; read exact permitted variables from actual created container.
agent='tp-agent-'+os.environ['TP819_PROJECT']
ledger=json.loads(subprocess.check_output(['docker','exec',agent,'cat','/run/agent/state/state.json.activation'],text=True,timeout=30))
cid=ledger['instances']['broadlink-local']['container_id'];assert re.fullmatch('[a-f0-9]{64}',cid)
obj=json.loads(subprocess.check_output(['docker','inspect','--format','{{json .}}',cid],text=True,timeout=30))
assert obj['State']['Running']
env=obj['Config']['Env']
assert [x for x in env if x.startswith('BROADLINK_ALLOWED_IPS=')]==['BROADLINK_ALLOWED_IPS=172.31.219.240,172.31.219.241']
assert [x for x in env if x.startswith('BROADLINK_ENABLE_SWITCH_CONTROL=')]==['BROADLINK_ENABLE_SWITCH_CONTROL=false']
