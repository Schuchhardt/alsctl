# Writes testdata/fixtures/song12.xml: a synthetic Live 12 set for pkg/ops tests.
import sys
pid=[1000]
def P():
    pid[0]+=1; return pid[0]
class E:
    def __init__(s,tag,attrs=None,*kids): s.tag=tag; s.attrs=attrs or {}; s.kids=list(kids)
def V(tag,v): return E(tag,{'Value':str(v)})
def esc(v): return v.replace('&','&amp;').replace('"','&quot;').replace('<','&lt;').replace('>','&gt;')
def ser(e,d,out):
    a=''.join(' %s="%s"'%(k,esc(v)) for k,v in e.attrs.items())
    if not e.kids: out.append('\t'*d+'<%s%s />'%(e.tag,a)); return
    out.append('\t'*d+'<%s%s>'%(e.tag,a))
    for k in e.kids: ser(k,d+1,out)
    out.append('\t'*d+'</%s>'%e.tag)
def param(tag,manual,rng=None):
    k=[V('LomId',0),V('Manual',manual)]
    if rng: k.append(E('MidiControllerRange',None,V('Min',rng[0]),V('Max',rng[1])))
    k.append(E('AutomationTarget',{'Id':str(P())},V('LockEnvelope',0)))
    return E(tag,None,*k)
VOL=('0.0003162277571','1.99526238'); SEND=('0.0003162277571','1')
def routing(tag,t,u,l): return E(tag,None,V('Target',t),V('UpperDisplayString',u),V('LowerDisplayString',l))
def mixer(sends=1,extra=()):
    return E('Mixer',None,V('LomId',0),param('On','true'),
             E('Sends',None,*[E('TrackSendHolder',{'Id':str(i)},param('Send','0.0003162277571',SEND),V('EnabledByUser','true')) for i in range(sends)]),
             param('Speaker','true'),V('SoloSink','false'),param('Pan','0',('-1','1')),param('Volume','1',VOL),*extra)
def name(n,user=None): return E('Name',None,V('EffectiveName',n),V('UserName',n if user is None else user),V('Annotation',''))
def slot(i,clip=None):
    return E('ClipSlot',{'Id':str(i)},V('LomId',0),E('ClipSlot',None,E('Value',None,*([clip] if clip else []))),V('HasStop','true'),V('NeedRefreeze','true'))
def midiclip(cid):
    return E('MidiClip',{'Id':str(cid),'Time':'0'},V('LomId',0),V('CurrentStart',0),V('CurrentEnd',4),V('Name','Riff'),
      E('Notes',None,E('KeyTracks',None,E('KeyTrack',{'Id':'0'},E('Notes',None,E('MidiNoteEvent',{'Time':'0','Duration':'1','Velocity':'100','VelocityDeviation':'0','OffVelocity':'64','Probability':'1','IsEnabled':'true','NoteId':'1'})),V('MidiKey',60))),
        E('NoteIdGenerator',None,V('NextId',2))))
def envs(*pairs):
    return E('AutomationEnvelopes',None,E('Envelopes',None,*[E('AutomationEnvelope',{'Id':str(i)},E('EnvelopeTarget',None,V('PointeeId',t)),E('Automation',None,E('Events',None,*ev))) for i,(t,ev) in enumerate(pairs)]))
def track(kind,tid,nm,group,out,inp=None,slots=None,user=None,envelopes=None):
    m=mixer()
    dc=[routing('AudioInputRouting',*(inp or ('AudioIn/External/S0','Ext. In','1/2'))),
        routing('MidiInputRouting','MidiIn/External.All/-1','Ext: All Ins',''),
        routing('AudioOutputRouting',*out),
        routing('MidiOutputRouting','MidiOut/None','None',''),m]
    kids=[V('LomId',0),name(nm,user),V('Color',3),envs(*(envelopes(m) if envelopes else [])),V('TrackGroupId',group)]
    if kind=='GroupTrack':
        kids.append(E('Slots',None,*[E('GroupTrackSlot',{'Id':str(i)},V('LomId',0)) for i in range(2)]))
    elif slots is not None:
        dc.append(E('MainSequencer',None,E('ClipSlotList',None,*slots)))
    dc.append(E('DeviceChain',None,E('Devices')))
    kids.append(E('DeviceChain',None,*dc))
    return E(kind,{'Id':str(tid)},*kids)
def vol_env(m):
    vid=[k for k in m.kids if k.tag=='Volume'][0].kids[-1].attrs['Id']
    return [(vid,[E('FloatEvent',{'Id':'0','Time':'-63072000','Value':'1'}),E('FloatEvent',{'Id':'1','Time':'16','Value':'0.5'})])]
tracks=E('Tracks',None,
  track('AudioTrack',3,'Vox',-1,('AudioOut/Main','Master',''),('AudioIn/External/M0','Ext. In','1'),[slot(0),slot(1)]),
  track('GroupTrack',10,'Drums',-1,('AudioOut/Main','Master','')),
  track('MidiTrack',11,'Kick',10,('AudioOut/GroupTrack','Group',''),slots=[slot(0),slot(1,midiclip(0))],envelopes=vol_env),
  track('MidiTrack',14,'Hat',10,('AudioOut/GroupTrack','Group',''),slots=[slot(0),slot(1)]),
  track('ReturnTrack',12,'A-Reverb',-1,('AudioOut/Main','Master',''),user=''))
tempo=param('Tempo','120',('60','200')); ts=param('TimeSignature','201')
mm=mixer(sends=0,extra=(tempo,ts))
main=E('MainTrack',None,V('LomId',0),name('Main'),V('Color',0),
  envs((tempo.kids[-1].attrs['Id'],[E('FloatEvent',{'Id':'0','Time':'-63072000','Value':'120'})]),(ts.kids[-1].attrs['Id'],[E('EnumEvent',{'Id':'0','Time':'-63072000','Value':'201'})])),
  V('TrackGroupId',-1),E('DeviceChain',None,routing('AudioOutputRouting','AudioOut/External/S0','Ext. Out','1/2'),mm))
def scene(i,n): return E('Scene',{'Id':str(i)},E('FollowAction',None,V('FollowActionEnabled','false')),V('Name',n),V('Annotation',''),V('Color',-1),V('Tempo',120),V('IsTempoEnabled','false'),V('TimeSignatureId',201),V('IsTimeSignatureEnabled','false'),V('LomId',0))
def loc(i,t,n): return E('Locator',{'Id':str(i)},V('LomId',0),V('Time',t),V('Name',n),V('Annotation',''),V('IsSongStart','false'))
ls=E('LiveSet',None,V('NextPointeeId',0),tracks,main,E('Scenes',None,scene(0,'Intro'),scene(1,'Drop')),E('Locators',None,E('Locators',None,loc(0,0,'Intro'),loc(1,32,'Drop'))))
ls.kids[0].attrs['Value']=str(pid[0]+1)
root=E('Ableton',{'MajorVersion':'5','MinorVersion':'12.0_12049','SchemaChangeCount':'7','Creator':'Synthetic fixture','Revision':'0'},ls)
out=[]; ser(root,0,out)
open(sys.argv[1],'w').write('<?xml version="1.0" encoding="UTF-8"?>\n'+'\n'.join(out)+'\n')
