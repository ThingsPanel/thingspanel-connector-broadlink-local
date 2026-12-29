from lab_api import *
import uuid
admin,tenant=init()
p=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'broadlink-local'})
cfg={'address':'172.31.219.240','mac':'aabbccddeeff','model':'SP3S-EU','local_access_authorized':True,'allow_switch_control':True}
voucher=json.dumps(cfg)
a=api('POST','/api/v1/service/access',tenant,{'name':'CONTROL-LAB-BROADLINK','service_plugin_id':p['id'],'voucher':voucher})
dis=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})['list'];assert len(dis)==1
assert json.loads(dis[0]['protocol_config'])['remote_id']=='aabbccddeeff'
fields=[]
for k,name,kind,unit in [('on','开关状态','BOOL',None),('power_w','功率','FLOAT','W')]:
 f={'kind':'TELEMETRY','identifier':k,'nameI18n':{'default':name},'access':{'read':True,'write':False,'observe':True},'valueType':{'kind':kind}}
 if unit:f['unit']=unit
 fields.append(f)
param={'identifier':'on','nameI18n':{'default':'开关'},'valueType':{'kind':'BOOL'}}
fields.append({'kind':'COMMAND','identifier':'set_power','nameI18n':{'default':'开关'},'access':{'read':False,'write':True,'observe':False},'parameters':{'schemaVersion':1,'items':[param]}})
doc={'model':{'name':'CONTROL-LAB-BROADLINK','fields':fields},'resources':{'profile':{'author':'ThingsPanel','brand':'Broadlink fixture','modelNumber':'synthetic','tags':[],'cover':'','version':'1.0.0'},'webChartConfig':None,'appChartConfig':None}}
def native(method,path,body=None):
 return api(method,path,tenant,body,headers={'Authorization':'Bearer '+tenant,'Idempotency-Key':str(uuid.uuid4())})
created=native('POST','/api/v2/thing-model-commands/create',doc)
published=native('POST','/api/v2/thing-model-commands/publish',{'modelID':created['modelID'],'expectedDraftRevision':created['draftRevision'],'expectedResourcesRevision':created['resourcesRevision'],'changelog':'isolated synthetic command fixture'})
snapshot=native('GET',f"/api/v2/thing-models/{created['modelID']}/versions/{published['publishedRevision']}")
config=api('POST','/api/v1/device_config',tenant,{'name':'CONTROL-LAB-BROADLINK','device_type':'1','protocol_type':'MQTT','device_conn_type':'B'})
if isinstance(config,str):config={'id':config}
conf=api('GET','/api/v1/device_config/'+config['id'],tenant)
api('PUT','/api/v1/device_config',tenant,{'id':config['id'],'native_thing_model_id':snapshot['modelID'],'native_thing_model_snapshot_id':snapshot['snapshotID'],'native_thing_model_revision':snapshot['publishedRevision'],'native_binding_revision':conf.get('native_binding_revision',0)})
result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':a['id'],'device_list':[{'device_name':'CONTROL-LAB-BROADLINK','device_number':dis[0]['device_number'],'device_config_id':config['id'],'protocol_config':dis[0]['protocol_config']}]})
if isinstance(result,list) and len(result)==1 and result[0].get('id'):d=result[0]
else:
 rows=api('GET','/api/v1/device/list',tenant,query={'name':'CONTROL-LAB-BROADLINK','page':1,'page_size':10})['list']
 d=next(x for x in rows if x['name']=='CONTROL-LAB-BROADLINK')
save_private('broadlink-control-fixture.json',{'device_id':d['id'],'voucher':voucher})
