#!/usr/bin/env python3
import pathlib, sys
sys.path.insert(0,str(pathlib.Path(__file__).resolve().parent.parent/"rm4-v1410"))
from lab_api import *
import datetime, sys
from math import isclose
admin,tenant=init()
state=read_private('p001-bound-ids.json')
assert set(state) in ({'BROADLINK'},{'BROADLINK','RM4'})
info=state['BROADLINK']
assert json.loads(info['voucher'])['model']=='SP3S-EU' and 'rm4_sensor_cable_installed' not in json.loads(info['voucher'])
def ts(v):
    if isinstance(v,(int,float)):return v/1000 if v>1e11 else v
    return datetime.datetime.fromisoformat(v.replace('Z','+00:00')).timestamp()
def eq(v,w):return v is w if isinstance(w,bool) else not isinstance(v,bool) and isinstance(v,(int,float)) and isclose(v,w,rel_tol=0,abs_tol=1e-8)
def entry():
    return next(e for e in api('GET','/api/v1/plugin/catalog',admin) if e['id']=='broadlink-local')
def until(f):
    for _ in range(40):
        try:
            v=f()
            if v:return v
        except (AssertionError,RuntimeError,KeyError,TypeError,urllib.error.URLError):pass
        time.sleep(5)
    raise RuntimeError('upgrade gate deadline')
def discovered(bound):
    d=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':info['voucher'],'page':1,'page_size':10})
    return any(r.get('device_number')==info['device_number'] and r.get('is_bind',False)==bound for r in d.get('list',[]))
def old_access_intact():
    plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'broadlink-local'})
    access=api('GET','/api/v1/service/access/list',tenant,query={'service_plugin_id':plugin['id'],'page':1,'page_size':10})
    matches=[a for a in access.get('list',[]) if a.get('id')==info['access_id']]
    assert len(matches)==1 and json.loads(matches[0]['voucher'])==json.loads(info['voucher'])
    return True
def online():
    d=api('GET','/api/v1/device/online/status/'+info['device_id'],tenant)
    return d.get('is_online')==1 and d.get('device_status')==1
def rows():
    d=api('GET','/api/v1/telemetry/datas/current/'+info['device_id'],tenant)
    return {r['key']:r for r in d if r.get('device_id')==info['device_id'] and r.get('ts') is not None}
def hist(key):
    now=int(time.time())
    return [r for r in api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':info['device_id'],'key':key,'start_time':now-900,'end_time':now+2}) if r.get('device_id')==info['device_id'] and r.get('key')==key and r.get('ts') is not None]
phase=sys.argv[1]
if phase=='before':
    e=entry()['installation'];assert e['state']=='enabled' and e['version']=='1.0.0'
    def capture():
        assert discovered(True) and online() and old_access_intact()
        r=rows();assert all(eq(r[k]['value'],v) for k,v in info['expected'].items())
        h={k:max((i for i in hist(k) if eq(i['value'],v)),key=lambda i:ts(i['ts']))['ts'] for k,v in info['expected'].items()}
        return h
    prior=until(capture)
    save_private('upgrade-prior.json',{'installation_id':e['id'],'generation':e['generation'],'samples':prior,'device_id':info['device_id'],'voucher':info['voucher']})
elif phase=='apply':
    old=read_private('upgrade-prior.json');e=until(lambda: entry() if entry()['version']=='1.1.0' else None)
    assert e['installation']['id']==old['installation_id']
    r=api('PUT','/api/v1/plugin/installs/'+old['installation_id']+'/config',admin,{'config':{'BROADLINK_ALLOWED_IPS':'172.31.219.240,172.31.219.241'}});assert r['id']==old['installation_id']
    def installed():
        r=api('GET','/api/v1/plugin/installs/'+old['installation_id'],admin)
        return r.get('state')=='enabled' and r.get('version')=='1.1.0' and r['generation']>old['generation']
    until(installed)
elif phase=='after':
    old=read_private('upgrade-prior.json')
    assert info['device_id']==old['device_id'] and info['voucher']==old['voucher']
    def check():
        assert discovered(True) and online() and old_access_intact()
        r=rows();assert eq(r['on']['value'],True) and eq(r['power_w']['value'],56.78)
        for k,t in old['samples'].items():
            assert ts(r[k]['ts'])>ts(t)
            assert any(abs(ts(i['ts'])-ts(t))<.001 and eq(i['value'],info['expected'][k]) for i in hist(k))
        return True
    until(check)
elif phase=='mixed':
    old=read_private('upgrade-prior.json')
    assert set(state)=={'BROADLINK','RM4'}
    a,b=state['BROADLINK'],state['RM4']
    assert a['device_id']!=b['device_id'] and a['access_id']!=b['access_id'] and a['device_number']!=b['device_number']
    assert json.loads(a['voucher'])['address']=='172.31.219.240'
    assert json.loads(b['voucher'])['address']=='172.31.219.241'
    def capture_both():
        global info
        record={}
        for key,expect in [('BROADLINK',{'on':True,'power_w':56.78}),('RM4',{'temperature_c':23.45,'humidity_pct':56.78})]:
            info=state[key]
            assert discovered(True) and online() and old_access_intact()
            values=rows()
            assert all(eq(values[k]['value'],v) for k,v in expect.items())
            for k,v in expect.items():
                assert any(eq(i['value'],v) for i in hist(k))
            if key=='BROADLINK':
                assert info['device_id']==old['device_id'] and info['voucher']==old['voucher']
                for k,t in old['samples'].items():
                    assert ts(values[k]['ts'])>ts(t)
                    assert any(abs(ts(i['ts'])-ts(t))<.001 and eq(i['value'],a['expected'][k]) for i in hist(k))
            record[key]={k:ts(values[k]['ts']) for k in expect}
        return record
    first=until(capture_both)
    def fresh_both():
        now=capture_both()
        assert all(now[d][k]>v for d,m in first.items() for k,v in m.items())
        return True
    until(fresh_both)
elif phase=='unbind':
    for task in ('BROADLINK','RM4'):
        info=state[task]
        until(online)
        api('DELETE','/api/v1/device/'+info['device_id'],tenant)
        until(lambda:discovered(False))
else:raise ValueError('invalid phase')
