"""Read-only consistency audit of Ableton Live .als files (Phase 2 of the alsctl audit).

usage: python3 -I als_audit.py OUT.json FILE.als [FILE.als ...]

Never writes to the .als files. Checks are derived from the user's own sets:
  - pointee space = tags ending in 'Target', 'Pointee', 'ControllerTargets.N' (global ids)
  - every other Id attribute is list-local (unique among siblings)
  - MidiClip NoteIdGenerator/NextId > max NoteId
"""
import collections, gzip, json, os, re, sys, xml.etree.ElementTree as ET

POINTEE_RX = re.compile(r'(Target$|^Pointee$|^ControllerTargets\.\d+$)')


def gzip_origin(b):
    flg, xfl, osb = b[3], b[8], b[9]
    mtime = int.from_bytes(b[4:8], 'little')
    if flg == 0 and osb == 3 and mtime == 0:
        return 'live'
    if flg & 8 and osb == 255:
        return 'python-gzip'
    return f'other(flg={flg},os={osb})'


def audit(path):
    F = []  # findings: (severity, code, detail)
    add = lambda sev, code, detail: F.append({'sev': sev, 'code': code, 'detail': detail})
    raw = open(path, 'rb').read()
    info = {'file': path, 'gz_bytes': len(raw), 'origin': gzip_origin(raw)}
    x = gzip.decompress(raw)
    info['xml_bytes'] = len(x)
    decl = x.split(b'\n', 1)[0]
    info['decl'] = decl.decode('utf-8', 'replace')
    if decl.rstrip(b'\r') != b'<?xml version="1.0" encoding="UTF-8"?>':
        add('low', 'xml_decl_differs', info['decl'])
    if b'\r\n' in x[:4096]:
        info['line_endings'] = 'crlf'
    info['trailing_newline'] = x.endswith(b'\n')
    if x[:3] == b'\xef\xbb\xbf':
        add('high', 'bom', 'UTF-8 BOM present')

    root = ET.fromstring(x)
    info['root'] = dict(root.attrib)
    ls = root.find('LiveSet')
    parent = {c: p for p in root.iter() for c in p}

    # ---- pointee space ----
    pointees = collections.defaultdict(list)
    for e in root.iter():
        if 'Id' in e.attrib and POINTEE_RX.search(e.tag):
            pointees[int(e.get('Id'))].append(e)
    dups = {k: [e.tag for e in v] for k, v in pointees.items() if len(v) > 1}
    if dups:
        add('critical', 'duplicate_pointee_ids', {'count': len(dups), 'sample': dict(list(dups.items())[:8])})
    npe = ls.find('NextPointeeId')
    npid = int(npe.get('Value')) if npe is not None else None
    mx = max(pointees) if pointees else 0
    info['next_pointee_id'] = npid
    info['max_pointee_id'] = mx
    if npid is not None and npid <= mx:
        add('critical', 'next_pointee_id_not_above_max', {'NextPointeeId': npid, 'max': mx})

    # ---- list-local ids ----
    local_dups = collections.Counter()
    local_samples = []
    for p in root.iter():
        seen = collections.defaultdict(int)
        for c in p:
            if 'Id' in c.attrib and not POINTEE_RX.search(c.tag):
                seen[(c.get('Id'))] += 1
        bad = [k for k, n in seen.items() if n > 1]
        if bad:
            local_dups[p.tag] += len(bad)
            if len(local_samples) < 8:
                local_samples.append({'parent': p.tag, 'grandparent': parent.get(p, p).tag, 'ids': bad[:5]})
    if local_dups:
        add('critical', 'non_unique_list_ids', {'by_parent_tag': dict(local_dups), 'sample': local_samples})

    # ---- MIDI note ids ----
    bad_notes = 0
    total_notes = disabled_notes = 0
    for clip in root.iter('MidiClip'):
        ids = [int(n.get('NoteId')) for n in clip.iter('MidiNoteEvent') if n.get('NoteId') is not None]
        total_notes += sum(1 for _ in clip.iter('MidiNoteEvent'))
        disabled_notes += sum(1 for n in clip.iter('MidiNoteEvent') if n.get('IsEnabled') == 'false')
        gen = clip.find('Notes/NoteIdGenerator/NextId')
        if ids and len(set(ids)) != len(ids):
            bad_notes += 1
        if ids and gen is not None and int(gen.get('Value')) <= max(ids):
            bad_notes += 1
    if bad_notes:
        add('critical', 'midi_note_ids', {'clips_with_problems': bad_notes})
    info['notes_total'] = total_notes
    info['notes_disabled'] = disabled_notes

    # ---- references by PointeeId ----
    owner = {}
    tracks = list(ls.find('Tracks'))
    main = ls.find('MainTrack') if ls.find('MainTrack') is not None else ls.find('MasterTrack')
    prehear = ls.find('PreHearTrack')
    for t in tracks + [x for x in (main, prehear) if x is not None]:
        for e in t.iter():
            if 'Id' in e.attrib and POINTEE_RX.search(e.tag):
                owner[int(e.get('Id'))] = t
    broken, cross = [], []
    for e in root.iter('PointeeId'):
        v = int(e.get('Value'))
        if v not in pointees:
            broken.append(v)
            continue
        # which track holds the envelope?
        q = e
        while q is not None and q.tag not in ('AudioTrack', 'MidiTrack', 'GroupTrack', 'ReturnTrack', 'MainTrack', 'MasterTrack', 'PreHearTrack'):
            q = parent.get(q)
        if q is not None and owner.get(v) is not None and owner[v] is not q:
            cross.append(v)
    info['pointee_refs'] = sum(1 for _ in root.iter('PointeeId'))
    if broken:
        add('critical', 'broken_pointee_refs', {'count': len(broken), 'sample': broken[:10]})
    if cross:
        add('high', 'envelope_targets_other_track', {'count': len(cross), 'sample': cross[:10]})

    # ---- tracks ----
    tids = [t.get('Id') for t in tracks]
    if len(set(tids)) != len(tids):
        add('critical', 'duplicate_track_ids', [k for k, n in collections.Counter(tids).items() if n > 1])
    names = [t.find('Name/EffectiveName').get('Value') for t in tracks]
    dn = [k for k, n in collections.Counter(names).items() if n > 1]
    if dn:
        add('medium', 'duplicate_track_names', dn)
    groups = {t.get('Id') for t in tracks if t.tag == 'GroupTrack'}
    returns = [t for t in tracks if t.tag == 'ReturnTrack']
    scenes = ls.find('Scenes')
    n_scenes = len(list(scenes)) if scenes is not None else None
    info['tracks'] = collections.Counter(t.tag for t in tracks)
    info['scenes'] = n_scenes
    for t in tracks:
        nm = t.find('Name/EffectiveName').get('Value')
        g = t.find('TrackGroupId').get('Value')
        if g != '-1' and g not in groups:
            add('critical', 'track_group_missing', {'track': nm, 'TrackGroupId': g})
        tgt = t.find('DeviceChain/AudioOutputRouting/Target')
        if tgt is not None:
            tv = tgt.get('Value')
            if g == '-1' and tv == 'AudioOut/GroupTrack':
                add('critical', 'ungrouped_track_routed_to_group', {'track': nm})
            m = re.match(r'AudioOut/Track\.(\d+)', tv)
            if m and m.group(1) not in tids:
                add('high', 'routing_to_missing_track', {'track': nm, 'target': tv})
        if t.tag == 'GroupTrack':
            n_slots = len(t.findall('Slots/GroupTrackSlot'))
        elif t.tag == 'ReturnTrack':
            n_slots = None  # return tracks carry no launchable slots
        else:
            n_slots = len(t.findall('DeviceChain/MainSequencer/ClipSlotList/ClipSlot'))
        if n_slots is not None and n_scenes is not None and n_slots != n_scenes:
            add('high', 'clipslots_vs_scenes', {'track': nm, 'tag': t.tag, 'slots': n_slots, 'scenes': n_scenes})
        sends = t.findall('DeviceChain/Mixer/Sends/TrackSendHolder')
        if len(sends) != len(returns):
            add('high', 'sends_vs_returns', {'track': nm, 'sends': len(sends), 'returns': len(returns)})

    # ---- mandatory master envelopes (Live 12 schema) ----
    if main is not None and main.find('DeviceChain/Mixer/Tempo/AutomationTarget') is not None:
        env_ids = {e.find('EnvelopeTarget/PointeeId').get('Value') for e in main.findall('AutomationEnvelopes/Envelopes/AutomationEnvelope')}
        for p in ('Tempo', 'TimeSignature'):
            at = main.find(f'DeviceChain/Mixer/{p}/AutomationTarget')
            if at is not None and at.get('Id') not in env_ids:
                add('high', 'master_envelope_missing', p)

    # ---- samples ----
    missing, docs, rel_only = [], 0, 0
    for fr in root.iter('FileRef'):
        p = fr.find('Path')
        if p is None:  # Live 8 schema: RelativePath elements + SearchHint
            continue
        pv = p.get('Value')
        if not pv:
            continue
        if not os.path.exists(pv):
            missing.append(pv)
        if '/Documents/' in pv:
            docs += 1
    info['filerefs'] = sum(1 for _ in root.iter('FileRef'))
    if missing:
        add('info', 'sample_paths_missing', {'count': len(set(missing)), 'sample': sorted(set(missing))[:5]})
    if docs:
        add('low', 'samples_under_Documents', {'count': docs, 'note': 'Live needs macOS access to ~/Documents'})

    # ---- bloat ----
    sess = sum(1 for t in tracks for v in t.findall('DeviceChain/MainSequencer/ClipSlotList/ClipSlot/ClipSlot/Value') if len(v))
    arr = sum(len(list(ev)) for t in tracks for ev in t.findall('DeviceChain/MainSequencer/*/ArrangerAutomation/Events'))
    info['session_clips'] = sess
    info['arrangement_clips'] = arr
    if total_notes and disabled_notes / total_notes > 0.25:
        add('medium', 'many_disabled_notes', {'disabled': disabled_notes, 'total': total_notes})
    info['findings'] = F
    return info


if __name__ == '__main__':
    out = []
    for p in sys.argv[2:]:
        try:
            out.append(audit(p))
        except Exception as e:  # report and continue
            out.append({'file': p, 'error': repr(e)})
        r = out[-1]
        sev = collections.Counter(f['sev'] for f in r.get('findings', []))
        print(f"{os.path.basename(p)[:60]:60s} {r.get('origin','?'):12s} {dict(sev) or 'ok'} {r.get('error','')}", flush=True)
    json.dump(out, open(sys.argv[1], 'w'), indent=1, default=str)
