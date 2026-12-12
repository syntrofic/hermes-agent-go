-- Shared by the Python recording and Go replay. Use only on fixture copies.
UPDATE sessions SET ended_at = last_activity_at WHERE source = 'cli';
UPDATE sessions SET pinned = 1 WHERE id = 'sess-alpha';
UPDATE sessions SET archived = 1 WHERE id = 'sess-gamma';
INSERT INTO system_prompts(hash, prompt)
VALUES ('fixture-prompt', 'Hello world'), ('fixture-tools', '["memory"]');
UPDATE sessions SET system_prompt_hash = 'fixture-prompt', tool_names = 'fixture-tools',
    model_config = '{"_reset_from":"  previous ","_branched_from":"parent"}',
    title = 'DB_PASSWORD=TESTONLY-example-credential', message_count = 3
WHERE id = 'sess-beta';
INSERT INTO messages(session_id, role, content, timestamp, active, compacted, _compressed_summary,
                     tool_calls, display_metadata, message_uid)
VALUES
('sess-beta', 'assistant', 'Old turn', 1769947201.125, 0, 1, 0,
 '[{"id":"one","function":{"name":"memory","arguments":"{}"}}]', '{"test":1}', 'fixture-inactive'),
('sess-beta', 'user', char(0) || 'json:[{"type":"text","text":"Hi"}]', 1769947200.375, 1, 0, 1,
 NULL, NULL, 'fixture-summary');
INSERT INTO sessions(id, source, title, started_at, ended_at, end_reason, parent_session_id, model_config, message_count)
VALUES ('lineage-a', 'fixture', 'First segment', 1700000000, 1700000010, 'compression', NULL, NULL, 1),
       ('lineage-fork', 'fixture', 'Fork', 1700000011, 1700000012, NULL, 'lineage-a', '{"_branched_from":"lineage-a"}', 1),
       ('lineage-reset', 'fixture', 'Reset', 1700000012, 1700000013, NULL, 'lineage-a', '{"_reset_from":"lineage-a"}', 1),
       ('lineage-b', 'fixture', 'Last & <> segment!', 1700000013, 1700000014, NULL, 'lineage-a', '{"_branched_from":"other"}', 1);
INSERT INTO messages(session_id, role, content, timestamp, message_uid)
VALUES ('lineage-a', 'user', 'Initial question', 1700000000, 'fixture-first'),
       ('lineage-fork', 'user', 'Fork question', 1700000011, 'fixture-fork'),
       ('lineage-reset', 'user', 'Reset question', 1700000012, 'fixture-reset'),
       ('lineage-b', 'assistant', 'Last answer', 1700000013, 'fixture-last');
