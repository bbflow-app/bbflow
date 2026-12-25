-- Synthetic records of format 47, the format before the current one. The upgrade test
-- loads them into a database that the migrations made up to that format.
DELETE FROM settings;
DELETE FROM tools;
DELETE FROM server;
INSERT INTO projects(id,name,workspace,created,position) VALUES
    ('project','Saved project','/missing/workspace','2026-10-01T00:00:00Z',0);
INSERT INTO sessions(id,title,workspace,created,project_id,archived) VALUES
    ('saved','Saved café','/missing/workspace','2026-10-01T01:00:00Z','project',1),
    ('active','Interrupted work','/missing/other','2026-10-01T02:00:00Z',NULL,0);
INSERT INTO runs(id,session_id,status,started,ended,pid,detail) VALUES
    ('finished','saved','exited','2026-10-01T01:00:01Z','2026-10-01T01:10:00Z',123,'exit status 7'),
    ('unfinished','active','running','2026-10-01T02:00:01Z','',456,'');
INSERT INTO event_log(seq,session_id,run_id,kind,created) VALUES
    (7,'saved','finished','start','2026-10-01T01:00:01Z'),
    (42,'saved','finished','input','2026-10-01T01:00:02Z'),
    (43,'saved','finished','output','2026-10-01T01:00:03Z'),
    (44,'saved','','attachment','2026-10-01T01:00:04Z'),
    (45,'saved','','draft','2026-10-01T01:00:05Z');
-- The sequence 900 belonged to a deleted event. No later event can reuse it.
UPDATE sqlite_sequence SET seq=900 WHERE name='event_log';
INSERT INTO terminal_io(seq,data,text) VALUES
    (42,X'68656C6C6F0D0300',''),
    (43,X'1B5B33326D636166C3A91B5B306D0D0A','café');
INSERT INTO session_event_data(seq,data,text) VALUES
    (7,CAST('{"command":["/bin/sh","-i"],"workspace":"/missing/workspace","cols":80,"rows":24}' AS BLOB),''),
    (44,X'0001FF0D0A','{"name":"example.bin","mediaType":"application/octet-stream","size":5}'),
    (45,CAST('{"text":"Keep this draft","attachments":[44],"pending":true}' AS BLOB),'');
INSERT INTO chat_turns(run_id,message_seq,message_source) VALUES('finished',45,'recorded');
INSERT INTO preparations(session_id,revision,state,data) VALUES
    ('saved',7,'launched','{"toolId":"removed-tool","toolName":"Old tool","command":"old-tool --interactive","base":"main","worktree":true,"toolType":"custom","model":"","effort":"","permission":""}');
INSERT INTO worktrees(session_id,path,repository,base,commit_id,branch,state) VALUES
    ('saved','/missing/worktree','/missing/repo','main','abcdef','saved-branch','ready');
INSERT INTO prompt_groups(id,position,name) VALUES('git',0,'Git');
INSERT INTO prompts(id,position,group_id,name,text) VALUES
    ('review',0,NULL,'Review PR','Review PR #'),
    ('checks',1,'git','Run checks','Run make check.');
INSERT INTO tools(id,position,plugin_id,origin,name,enabled,path,command,first_message) VALUES
    ('builtin-codex',0,'codex','builtin','Codex',1,'','codex --no-alt-screen','argument'),
    ('claude',1,'claude','builtin','Claude Code',1,'/opt/tools/bin/claude','/opt/tools/bin/claude','argument'),
    ('builtin-agy',2,'agy','builtin','Antigravity',0,'','agy','argument'),
    ('builtin-pi',3,'pi','builtin','Pi',0,'','pi --tui-mode regular','argument');
INSERT INTO artifacts(id,session_id,html) VALUES('original','saved',CAST('<p>café</p>' AS BLOB));
INSERT INTO external_plugins(id,position,manifest) VALUES
    ('acme/old',0,'{"apiVersion":3,"id":"acme/old","name":"Old Agent","program":"old-agent","models":{"source":"static","items":[{"id":"m1","name":"M1"}]},"terminal":{"args":["--tui"],"model":{"args":["--model","{model}"]}},"title":{"args":["-p"],"model":{"args":["--model","{model}"]}}}');
INSERT INTO settings(id,revision,appearance,default_tool_id,shell_enabled,default_mode,use_worktree,git_base,title_plugin_id,title_model,title_effort,check_tools,check_updates,port,remote_enabled,remote_host,remote_login) VALUES
    (1,9,'dark',NULL,1,'terminal',1,'main','codex','gpt-6-luna','low',0,0,50000,1,'my-mac.example.ts.net','user@example.com');
INSERT INTO server(id,port) VALUES(1,43117);
