package task

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"sync"
	"time"
)

// 轮次的时间线：每一轮从哪一刻开始、每个清单项是在第几轮开始做的。都从事件日志里读出来，不另存一份，
// 所以轮次计数（Task.Rounds）开始之前的老记录也分得出轮次：界面按它把清单项和各版文件归到各自那一轮。

// roundTimeline 是一个任务的事件日志读到 offset 为止得到的时间线；日志只追加，下次接着读。
type roundTimeline struct {
	offset int64
	starts []time.Time
	items  map[string]int
}

var roundTimelines sync.Map

// applyRoundTimeline 把时间线填进任务的投影字段。读不到日志（旧任务的事件内嵌在任务记录里）就按已载入的事件算。
func (f *Store) applyRoundTimeline(t *Task) {
	path, err := f.taskEventsPath(t.ID)
	if err != nil {
		return
	}
	line := &roundTimeline{items: map[string]int{}}
	if cached, ok := roundTimelines.Load(path); ok {
		line = cached.(*roundTimeline)
	}
	file, err := os.Open(path)
	if err != nil {
		fresh := &roundTimeline{items: map[string]int{}}
		for _, event := range t.Events {
			fresh.add(event)
		}
		t.RoundStarts, t.ItemRounds = fresh.starts, fresh.items
		return
	}
	defer file.Close()
	if info, statErr := file.Stat(); statErr != nil || info.Size() < line.offset {
		line = &roundTimeline{items: map[string]int{}}
	}
	// 接着上次的位置读；别的请求可能同时在读，所以在副本上追加再换进缓存。
	next := &roundTimeline{offset: line.offset, starts: append([]time.Time(nil), line.starts...), items: make(map[string]int, len(line.items))}
	for id, round := range line.items {
		next.items[id] = round
	}
	if _, err = file.Seek(next.offset, io.SeekStart); err != nil {
		return
	}
	reader := bufio.NewReader(file)
	for {
		data, readErr := reader.ReadBytes('\n')
		// 没写完的最后一行留到下次。
		if readErr != nil || len(data) == 0 || data[len(data)-1] != '\n' {
			break
		}
		next.offset += int64(len(data))
		var event AutonomousEvent
		if json.Unmarshal(data, &event) == nil {
			next.add(event)
		}
	}
	roundTimelines.Store(path, next)
	t.RoundStarts, t.ItemRounds = next.starts, next.items
}

func (l *roundTimeline) add(event AutonomousEvent) {
	if startsRound(event) {
		l.starts = append(l.starts, event.Time)
		return
	}
	// 一项开始做的那一轮：只记第一次（旧记录里这类事件叫 step）。
	if (event.Kind == "item_started" || event.Kind == "step") && event.NodeID != "" {
		if _, seen := l.items[event.NodeID]; !seen {
			l.items[event.NodeID] = len(l.starts)
		}
	}
}
