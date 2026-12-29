from lab_api import *
import subprocess
admin,tenant=init()
device=read_private('broadlink-control-fixture.json')['device_id']
sim=os.environ['TP819_PROJECT']+'-simulator'
def fixture():
 return json.loads(subprocess.check_output(['docker','exec',sim,'wget','-qO-','http://127.0.0.1:8080/fixture-state']))
assert fixture()=={'on':False,'writes':0,'freeze':False}
for _ in range(40):
 try:
  st=api('GET','/api/v1/device/online/status/'+device,tenant)
  if st['is_online']==1 and st['device_status']==1:break
 except RuntimeError:pass
 time.sleep(5)
else:raise RuntimeError('fixture not online')
time.sleep(35)
def cmd(method,params,key,want):
 body={'device_id':device,'identify':method,'value':json.dumps(params),'idempotency_key':key,'ack_timeout_seconds':30,'expires_at':int((time.time()+90)*1000)}
 mid=api('POST','/api/v1/command/datas/pub',tenant,body)['message_id']
 for _ in range(55):
  status=api('GET','/api/v1/command/datas/status/'+mid,tenant)['status']
  if status in ('device_reported_success','device_reported_failure','failed','expired','cancelled'):
   assert status==want,(method,status,want);return body,mid
  time.sleep(1)
 raise RuntimeError('receipt timeout')
body,mid=cmd('set_power',{'on':True},'broadlink-power-one','device_reported_success')
assert fixture()=={'on':True,'writes':1,'freeze':False}
assert api('POST','/api/v1/command/datas/pub',tenant,body)['message_id']==mid and fixture()['writes']==1
print('PASS Broadlink broker-routed switch readback and duplicate suppression',flush=True)
cmd('set_power',{'on':False},'broadlink-switch-off','device_reported_success')
assert fixture()=={'on':False,'writes':2,'freeze':False}
print('PASS Broadlink independent switch off readback',flush=True)
subprocess.check_output(['docker','exec',sim,'wget','-qO-','--post-data=','http://127.0.0.1:8080/freeze'])
cmd('set_power',{'on':True},'broadlink-no-change','device_reported_failure')
assert fixture()=={'on':False,'writes':3,'freeze':True}
print('PASS Broadlink device ACK without state change is not platform success',flush=True)
