package epg

import (
	"context"
	"time"
)

// ExportChannel is one channel's guide for an XMLTV export.
type ExportChannel struct {
	ChannelID  int64
	Effective  string
	Programmes []Programme
}

// exportBatch channels' programmes are loaded per query, which keeps memory
// bounded however many channels there are.
const exportBatch = 50

// Export calls fn for each of the given channels, in order, with its
// programmes overlapping [from, to): guide data (shifted as configured),
// placeholder blocks, or nothing.
func (st *Store) Export(ctx context.Context, channelIDs []int64, from, to time.Time, fn func(ExportChannel) error) error {
	set, err := st.Settings(ctx)
	if err != nil {
		return err
	}
	for start := 0; start < len(channelIDs); start += exportBatch {
		ids := channelIDs[start:min(start+exportBatch, len(channelIDs))]
		ph, args := placeholders(ids)
		//nolint:gosec // G202: only "?" placeholders are joined in
		maps, err := st.queryMappings(ctx, set, ` WHERE c.id IN (`+ph+`)`, args...)
		if err != nil {
			return err
		}
		byID := make(map[int64]Mapping, len(maps))
		byShift := map[time.Duration]map[int64][]int{}
		for _, m := range maps {
			byID[m.ChannelID] = m
		}
		for i, id := range ids {
			m, ok := byID[id]
			if !ok || m.Effective != EffectiveGuide {
				continue
			}
			sh := time.Duration(m.ShiftMinutes) * time.Minute
			if byShift[sh] == nil {
				byShift[sh] = map[int64][]int{}
			}
			byShift[sh][m.GuideChannel.ID] = append(byShift[sh][m.GuideChannel.ID], i)
		}
		progs := make([][]Programme, len(ids))
		for sh, gids := range byShift {
			res, err := st.programmes(ctx, gids, from.Add(-sh), to.Add(-sh))
			if err != nil {
				return err
			}
			for gid, list := range res {
				for _, i := range gids[gid] {
					out := make([]Programme, 0, len(list))
					for _, p := range list {
						p.Start, p.Stop = p.Start.Add(sh), p.Stop.Add(sh)
						out = append(out, p)
					}
					progs[i] = out
				}
			}
		}
		for i, id := range ids {
			m, ok := byID[id]
			if !ok {
				continue
			}
			ec := ExportChannel{ChannelID: id, Effective: m.Effective, Programmes: progs[i]}
			switch m.Effective {
			case EffectiveDummy:
				ec.Programmes = dummy(m.ChannelName, from, to, time.Duration(set.DummyMinutes)*time.Minute)
			case EffectiveEvent:
				ec.Programmes = eventProgrammes(m.Event, from, to)
			}
			if err := fn(ec); err != nil {
				return err
			}
		}
	}
	return nil
}

func placeholders(ids []int64) (string, []any) {
	b := make([]byte, 0, len(ids)*3)
	args := make([]any, len(ids))
	for i, id := range ids {
		if i > 0 {
			b = append(b, ", "...)
		}
		b = append(b, '?')
		args[i] = id
	}
	return string(b), args
}
