package plugins

// EmitEventPlan is PluginContext.emit() admission without dispatch/queue/worker.
type EmitEventPlan struct {
	Qualified string
	Warning   string
	ErrorText string
	Admitted  bool
	Dispatch  DispatchEventPlan
}

// PlanEmitEvent mirrors emit() gates then PlanDispatchEvent over fixtures.
// payloadOK is true when payload is nil or a dict; false triggers TypeError typography.
// Does not enqueue, spawn, or invoke.
func PlanEmitEvent(
	pluginKey string,
	event any,
	payloadOK bool,
	subscriberCount, depth, pending int,
	queueFull bool,
) EmitEventPlan {
	qualified, warn, errText := ValidateEmitEventName(pluginKey, event)
	if errText != "" {
		return EmitEventPlan{Warning: warn, ErrorText: errText}
	}
	if !payloadOK {
		return EmitEventPlan{
			Qualified: qualified,
			ErrorText: EmitPayloadTypeError(pluginKey),
		}
	}
	return EmitEventPlan{
		Qualified: qualified,
		Admitted:  true,
		Dispatch:  PlanDispatchEvent(qualified, subscriberCount, depth, pending, queueFull),
	}
}

// AdmitSubscribeEvent is subscribe() empty-name gate. Empty error → may AppendEventSubscription.
// Does not register or require a live callable.
func AdmitSubscribeEvent(pluginName string, event any) (ok bool, errText string) {
	s, isStr := event.(string)
	if !isStr || s == "" {
		return false, SubscribeRequiresEventError(pluginName)
	}
	return true, ""
}

// QueuedEventEnvelope is a fixture stand-in for _QueuedPluginEvent (no contextvars / callables).
type QueuedEventEnvelope struct {
	Event         string
	Subscriptions []EventSubscription
	Depth         int // emitter depth + 1 at enqueue time
	Generation    int
}

// BuildQueuedEventEnvelope snapshots subscriptions and sets depth = emitterDepth+1.
// Does not put on a queue.
func BuildQueuedEventEnvelope(
	event string,
	subs []EventSubscription,
	emitterDepth, generation int,
) QueuedEventEnvelope {
	snap := make([]EventSubscription, len(subs))
	copy(snap, subs)
	return QueuedEventEnvelope{
		Event: event, Subscriptions: snap,
		Depth: emitterDepth + 1, Generation: generation,
	}
}

// EventQueueMaxsize documents official queue.Queue(maxsize=_EVENT_PENDING_CAP).
const EventQueueMaxsize = EventPendingCap

// DeliverEventPlan is _deliver_event selection without callback invoke.
type DeliverEventPlan struct {
	SilentDrop     bool     // generation mismatch at start → return
	WouldInvoke    []string // CallbackIDs that pass still-active re-check
	AbortedMidLoop bool     // generation changed mid-loop
	SkippedUnload  int      // snapshotted entries no longer live
	DepthSetTo     int
	DepthRestoreTo int
}

// PlanDeliverEvent mirrors _deliver_event gates over fixtures (no invoke / no worker).
// midLoopBumpAfter: after this many still-active passes, treat generation as mismatched
// (simulate unload/bump). Use -1 for no mid-loop bump. currentGeneration is compared
// at start and before each subscriber; when midLoopBumpAfter trips, further entries abort.
func PlanDeliverEvent(
	item QueuedEventEnvelope,
	currentGeneration int,
	liveSubs map[string][]EventSubscription,
	previousDepth int,
	midLoopBumpAfter int,
) DeliverEventPlan {
	plan := DeliverEventPlan{
		DepthSetTo:     item.Depth,
		DepthRestoreTo: previousDepth,
	}
	if EventDeliveryGenerationMismatch(item.Generation, currentGeneration) {
		plan.SilentDrop = true
		return plan
	}
	passed := 0
	for _, sub := range item.Subscriptions {
		gen := currentGeneration
		if midLoopBumpAfter >= 0 && passed >= midLoopBumpAfter {
			gen = currentGeneration + 1 // bumped
		}
		if EventDeliveryGenerationMismatch(item.Generation, gen) {
			plan.AbortedMidLoop = true
			break
		}
		if !SubscriberStillActive(liveSubs, item.Event, sub.Owner, sub.CallbackID) {
			plan.SkippedUnload++
			continue
		}
		plan.WouldInvoke = append(plan.WouldInvoke, sub.CallbackID)
		passed++
	}
	return plan
}

// IsEventGenerationIdle is the _wait_for_event_dispatch predicate over a fixture map
// (pending for generation == 0). Does not wait or notify.
func IsEventGenerationIdle(pendingByGen map[int]int, generation int) bool {
	if pendingByGen == nil {
		return true
	}
	return pendingByGen[generation] == 0
}

// BumpEventGeneration returns nextGeneration for fixture unload/invalidate sims.
// Does not clear queues or stop workers.
func BumpEventGeneration(current int) int {
	return current + 1
}
