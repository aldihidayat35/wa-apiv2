-- name: CountMessageStats :one
SELECT
    COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'inbound')::bigint AS inbound_count,
    COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound')::bigint AS outbound_sent_count,
    COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound' AND delivery_status IN ('delivered', 'read'))::bigint AS outbound_delivered_count,
    COUNT(DISTINCT conversation_id)::bigint AS active_contacts_count
FROM messages
WHERE sent_at >= $1 AND sent_at < $2
  AND gateway_message_id IS NOT NULL;

-- name: CountPendingActions :one
SELECT
    (SELECT COUNT(*)::bigint FROM orders WHERE needs_owner_price = TRUE AND status = 'draft') AS pending_prices,
    (SELECT COUNT(*)::bigint FROM assignments WHERE status = 'awaiting_review') AS pending_reviews,
    (SELECT COUNT(*)::bigint FROM assignments WHERE status = 'open') AS open_jobs,
    (SELECT COUNT(*)::bigint FROM withdrawals WHERE status IN ('requested', 'processing')) AS pending_withdrawals,
    (SELECT COUNT(*)::bigint FROM deliveries WHERE status IN ('failed', 'needs_reconciliation')) AS failed_deliveries;
