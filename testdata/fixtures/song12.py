# Writes testdata/fixtures/song12.xml: a synthetic Live 12 set for pkg/ops tests.
import sys
pid=[1000]
def P():
    pid[0]+=1; return pid[0]
class E:
    def __init__(s,tag,attrs=None,*kids): s.tag=tag; s.attrs=attrs or {}; s.kids=list(kids); s.text=None
def V(tag,v): return E(tag,{'Value':str(v)})
def esc(v): return v.replace('&','&amp;').replace('"','&quot;').replace('<','&lt;').replace('>','&gt;')
def ser(e,d,out):
    a=''.join(' %s="%s"'%(k,esc(v)) for k,v in e.attrs.items())
    if e.text is not None: out.append('\t'*d+'<%s%s>%s</%s>'%(e.tag,a,e.text,e.tag)); return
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
def note(t,d,v,nid,on=True): return E('MidiNoteEvent',{'Time':str(t),'Duration':str(d),'Velocity':str(v),'VelocityDeviation':'0','OffVelocity':'64','Probability':'1','IsEnabled':'true' if on else 'false','NoteId':str(nid)})
def midiclip(cid,time=0,start=0,end=4,nm='Riff',keys=((60,((0,1,100),)),),loop=True,color=3):
    nid=[0]
    def kt(i,key,ns):
        evs=[]
        for t,d,v in ns:
            nid[0]+=1; evs.append(note(t,d,v,nid[0]))
        return E('KeyTrack',{'Id':str(i)},E('Notes',None,*evs),V('MidiKey',key))
    kts=[kt(i,k,ns) for i,(k,ns) in enumerate(keys)]
    ln=end-start
    grid=lambda tag,snap,fixed: E(tag,None,V('FixedNumerator',1),V('FixedDenominator',16),V('GridIntervalPixel',20),V('Ntoles',2),V('SnapToGrid',snap),V('Fixed',fixed))
    return E('MidiClip',{'Id':str(cid),'Time':str(time)},V('LomId',0),V('LomIdView',0),V('CurrentStart',start),V('CurrentEnd',end),
      E('Loop',None,V('LoopStart',0),V('LoopEnd',ln),V('StartRelative',0),V('LoopOn','true' if loop else 'false'),V('OutMarker',ln),V('HiddenLoopStart',0),V('HiddenLoopEnd',ln)),
      V('Name',nm),V('Annotation',''),V('Color',color),V('LaunchMode',0),V('LaunchQuantisation',0),
      E('TimeSignature',None,E('TimeSignatures',None,E('RemoteableTimeSignature',{'Id':'0'},V('Numerator',4),V('Denominator',4),V('Time',0)))),
      E('Envelopes',None,E('Envelopes')),E('ScrollerTimePreserver',None,V('LeftTime',0),V('RightTime',0)),E('TimeSelection',None,V('AnchorTime',0),V('OtherTime',0)),
      V('Legato','false'),V('Ram','false'),E('GrooveSettings',None,V('GrooveId',-1)),V('Disabled','false'),V('VelocityAmount',0),
      E('FollowAction',None,V('FollowTime',4),V('IsLinked','true'),V('LoopIterations',1),V('FollowActionA',4),V('FollowActionB',0),V('FollowChanceA',100),V('FollowChanceB',0),V('JumpIndexA',1),V('JumpIndexB',1),V('FollowActionEnabled','false')),
      grid('Grid','true','false'),V('FreezeStart',0),V('FreezeEnd',0),V('IsWarped','true'),V('TakeId',0),
      E('Notes',None,E('KeyTracks',None,*kts),E('PerNoteEventStore',None,E('EventLists')),E('NoteProbabilityGroups'),E('ProbabilityGroupIdGenerator',None,V('NextId',1)),E('NoteIdGenerator',None,V('NextId',nid[0]+1))),
      V('BankSelectCoarse',-1),V('BankSelectFine',-1),V('ProgramChange',-1),
      E('ScaleInformation',None,V('RootNote',0),V('Name','Major')),V('IsInKey','false'),grid('ExpressionGrid','false','false'))
def arrangement(*clips): return E('ClipTimeable',None,E('ArrangerAutomation',None,E('Events',None,*clips),E('AutomationTransformViewState',None,V('IsTransformPending','false'),E('TimeAndValueTransforms'))))
def envs(*pairs):
    return E('AutomationEnvelopes',None,E('Envelopes',None,*[E('AutomationEnvelope',{'Id':str(i)},E('EnvelopeTarget',None,V('PointeeId',t)),E('Automation',None,E('Events',None,*ev))) for i,(t,ev) in enumerate(pairs)]))
def device(tag,user='',*kids):
    return E(tag,{'Id':'0'},V('LomId',0),V('LomIdView',0),V('IsExpanded','true'),param('On','true'),V('ModulationSourceCount',0),
      E('ParametersListWrapper',{'LomId':'0'}),E('Pointee',{'Id':str(P())}),V('LastSelectedTimeableIndex',3),V('LastSelectedClipEnvelopeIndex',2),
      E('LastPresetRef',None,E('Value')),E('LockedScripts'),V('IsFolded','false'),V('ShouldShowPresetName','false'),V('UserName',user),V('Annotation',''),
      E('SourceContext',None,E('Value')),*kids)
def eq8():
    return device('Eq8','',E('Bands.0',None,E('ParameterA',None,param('IsOn','true'),param('Mode','3'),param('Freq','300',('30','22000')),param('Gain','0',('-15','15')))))
def comp(src):
    return device('Compressor2','',param('Threshold','1',('0.0003162277571','1.99526238')),
      E('SideChain',None,param('OnOff','false'),E('RoutedInput',None,E('Routable',None,V('Target',src[0]),V('UpperDisplayString',src[1]),V('LowerDisplayString',src[2])))))
def hexbuf(depth,data):
    h=data.hex().upper(); ind='\n'+'\t'*(depth+1)
    b=E('Buffer'); b.text=ind+ind.join(h[i:i+80] for i in range(0,len(h),80))+'\n'+'\t'*depth; return b
def plugin():
    pf=lambda i,nm,pidv: E('PluginFloatParameter',{'Id':str(i)},V('ParameterName',nm),V('ParameterId',pidv),V('VisualIndex',i),param('ParameterValue','0.25',('0','1')))
    # depth of Buffer: Ableton/LiveSet/Tracks/MidiTrack/DeviceChain/DeviceChain/Devices/PluginDevice/PluginDesc/VstPluginInfo/Preset/VstPreset/Buffer = 12
    vp=E('VstPreset',{'Id':'0'},V('Type',1178747752),V('ProgramCount',1),V('ParameterCount',2),hexbuf(12,bytes(range(256))*2),V('Name',''),V('UniqueId',1179014196),V('ByteOrder',2))
    info=E('VstPluginInfo',{'Id':'0'},V('Path','/Library/Audio/Plug-Ins/VST/Synth.vst'),V('PlugName','Synth'),V('UniqueId',1179014196),V('Category',2),E('Preset',None,vp))
    return device('PluginDevice','',E('PluginDesc',None,info),E('ParameterList',None,pf(0,'Cutoff',5),pf(1,'',-1)))
def limiter():
    return device('Limiter','',param('Ceiling','1',('0.0003162277571','1')),param('Lookahead','1'))
def pitcher():
    return device('MidiPitcher','',param('Pitch','0',('-128','128')))
def track(kind,tid,nm,group,out,inp=None,slots=None,user=None,envelopes=None,devices=(),arr=None):
    m=mixer()
    dc=[routing('AudioInputRouting',*(inp or ('AudioIn/External/S0','Ext. In','1/2'))),
        routing('MidiInputRouting','MidiIn/External.All/-1','Ext: All Ins',''),
        routing('AudioOutputRouting',*out),
        routing('MidiOutputRouting','MidiOut/None','None',''),m]
    kids=[V('LomId',0),name(nm,user),V('Color',3),envs(),V('TrackGroupId',group)]
    if kind=='GroupTrack':
        kids.append(E('Slots',None,*[E('GroupTrackSlot',{'Id':str(i)},V('LomId',0)) for i in range(2)]))
    elif slots is not None:
        ms=[E('ClipSlotList',None,*slots)]
        if arr is not None: ms.append(arrangement(*arr))
        dc.append(E('MainSequencer',None,*ms))
    # Live keeps one freeze slot per scene on audio and MIDI tracks, an empty list elsewhere
    nfreeze=len(slots) if (kind in ('MidiTrack','AudioTrack') and slots is not None) else 0
    dc.append(E('FreezeSequencer',None,E('ClipSlotList',None,*[slot(i) for i in range(nfreeze)])))
    devs=list(devices)
    for i,d in enumerate(devs): d.attrs['Id']=str(i)
    dc.append(E('DeviceChain',None,E('Devices',None,*devs)))
    if envelopes: kids[3]=envs(*envelopes(m,devs))
    kids.append(E('DeviceChain',None,*dc))
    return E(kind,{'Id':str(tid)},*kids)
def vol_env(m,devs):
    vid=[k for k in m.kids if k.tag=='Volume'][0].kids[-1].attrs['Id']
    lim=[k for k in devs[-1].kids if k.tag=='Ceiling'][0].kids[-1].attrs['Id']
    return [(vid,[E('FloatEvent',{'Id':'0','Time':'-63072000','Value':'1'}),E('FloatEvent',{'Id':'1','Time':'16','Value':'0.5'})]),
            (lim,[E('FloatEvent',{'Id':'0','Time':'-63072000','Value':'1'}),E('FloatEvent',{'Id':'1','Time':'8','Value':'0.8'})])]
tracks=E('Tracks',None,
  track('AudioTrack',3,'Vox',-1,('AudioOut/Main','Master',''),('AudioIn/External/M0','Ext. In','1'),[slot(0),slot(1)],devices=[eq8(),comp(('AudioIn/Track.11/PostFxOut','Kick','Post FX'))]),
  track('GroupTrack',10,'Drums',-1,('AudioOut/Main','Master','')),
  track('MidiTrack',11,'Kick',10,('AudioOut/GroupTrack','Group',''),slots=[slot(0),slot(1,midiclip(0))],envelopes=vol_env,devices=[pitcher(),plugin(),limiter()],
        arr=[midiclip(0,0,0,16,'Kick A',((36,((0,0.5,120),(1,0.5,110),(2,0.5,110),(3,0.5,110))),)),midiclip(3,32,32,48,'Kick B',((36,((0,0.5,120),)),(38,((1,0.25,90),))))]),
  track('MidiTrack',14,'Hat',10,('AudioOut/GroupTrack','Group',''),slots=[slot(0),slot(1)],arr=[]),
  track('ReturnTrack',12,'A-Reverb',-1,('AudioOut/Main','Master',''),user=''))
tempo=param('Tempo','120',('60','200')); ts=param('TimeSignature','201')
mm=mixer(sends=0,extra=(tempo,ts))
main=E('MainTrack',None,V('LomId',0),name('Main'),V('Color',0),
  envs((tempo.kids[-1].attrs['Id'],[E('FloatEvent',{'Id':'0','Time':'-63072000','Value':'120'})]),(ts.kids[-1].attrs['Id'],[E('EnumEvent',{'Id':'0','Time':'-63072000','Value':'201'})])),
  V('TrackGroupId',-1),E('DeviceChain',None,routing('AudioOutputRouting','AudioOut/External/S0','Ext. Out','1/2'),mm,E('DeviceChain',None,E('Devices',None,eq8()))))
def scene(i,n): return E('Scene',{'Id':str(i)},E('FollowAction',None,V('FollowActionEnabled','false')),V('Name',n),V('Annotation',''),V('Color',-1),V('Tempo',120),V('IsTempoEnabled','false'),V('TimeSignatureId',201),V('IsTimeSignatureEnabled','false'),V('LomId',0))
def loc(i,t,n): return E('Locator',{'Id':str(i)},V('LomId',0),V('Time',t),V('Name',n),V('Annotation',''),V('IsSongStart','false'))
ls=E('LiveSet',None,V('NextPointeeId',0),tracks,main,E('Scenes',None,scene(0,'Intro'),scene(1,'Drop')),E('Locators',None,E('Locators',None,loc(0,0,'Intro'),loc(1,32,'Drop'))))
ls.kids[0].attrs['Value']=str(pid[0]+1)
root=E('Ableton',{'MajorVersion':'5','MinorVersion':'12.0_12049','SchemaChangeCount':'7','Creator':'Synthetic fixture','Revision':'0'},ls)
out=[]; ser(root,0,out)
open(sys.argv[1],'w').write('<?xml version="1.0" encoding="UTF-8"?>\n'+'\n'.join(out)+'\n')
