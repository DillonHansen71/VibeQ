-- A monotonically increasing cursor works across processes and clock
-- changes. Each event commits or rolls back with the change it describes.
-- Keep messages, prompts, commands, feedback and logs in their source tables.
CREATE TABLE IF NOT EXISTS activity_events (
  sequence INTEGER PRIMARY KEY AUTOINCREMENT,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  subtask_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL,
  step TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT '',
  revision TEXT NOT NULL DEFAULT '',
  occurred_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z','now'))
);
CREATE INDEX IF NOT EXISTS event_tasks ON activity_events(parent_id,sequence);
CREATE INDEX IF NOT EXISTS question_events ON activity_events(source,sequence) WHERE kind='question';
-- Repair planning replaces the ID used to approve a proposal. Keep an
-- older discussion reference readable without reusing that authority.
CREATE TABLE IF NOT EXISTS discussion_refs (
  old_id TEXT PRIMARY KEY,
  current_id TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS current_discussion ON discussion_refs(current_id);
CREATE TRIGGER IF NOT EXISTS discussion_renewed AFTER UPDATE OF id ON input_requests
WHEN OLD.id!=NEW.id BEGIN
  UPDATE discussion_refs SET current_id=NEW.id WHERE current_id=OLD.id;
  INSERT INTO discussion_refs(old_id,current_id) VALUES(OLD.id,NEW.id);
END;
CREATE INDEX IF NOT EXISTS request_followups ON parents(follow_up_to) WHERE follow_up_to IS NOT NULL;

CREATE TRIGGER IF NOT EXISTS event_followup_insert AFTER INSERT ON parents
WHEN NEW.follow_up_to IS NOT NULL BEGIN
  INSERT INTO activity_events(parent_id,kind,status,source)
   VALUES(NEW.follow_up_to,'followup','added',NEW.id);
  INSERT INTO activity_events(parent_id,kind,status,source)
   VALUES(NEW.id,'followup','linked',NEW.follow_up_to);
END;

CREATE TRIGGER IF NOT EXISTS event_task_insert AFTER INSERT ON parents BEGIN
  INSERT INTO activity_events(parent_id,kind,status)
  VALUES(NEW.id,'task',NEW.status);
END;
CREATE TRIGGER IF NOT EXISTS event_task_state AFTER UPDATE OF status,merge_requested ON parents
WHEN NEW.status!=OLD.status OR NEW.merge_requested>OLD.merge_requested BEGIN
  INSERT INTO activity_events(parent_id,kind,status,revision)
  VALUES(NEW.id,'task',
    CASE WHEN NEW.status=OLD.status THEN 'merge_requested' ELSE NEW.status END,
    coalesce(NEW.landing_commit,NEW.candidate_commit,''));
END;

CREATE TRIGGER IF NOT EXISTS event_part_insert AFTER INSERT ON subtasks BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status)
  VALUES(NEW.parent_id,NEW.id,'assignment',NEW.key,NEW.status);
END;
CREATE TRIGGER IF NOT EXISTS event_part_state AFTER UPDATE OF status,merge_requested,held ON subtasks
WHEN NEW.status!=OLD.status OR NEW.merge_requested>OLD.merge_requested OR NEW.held!=OLD.held BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,revision)
  VALUES(NEW.parent_id,NEW.id,'assignment',NEW.key,
    CASE WHEN NEW.held=1 THEN 'held'
         WHEN NEW.merge_requested>OLD.merge_requested AND NEW.status=OLD.status THEN 'merge_requested'
         ELSE NEW.status END,
    coalesce(NEW.landing_commit,NEW.candidate_commit,''));
END;

CREATE TRIGGER IF NOT EXISTS event_phase_insert AFTER INSERT ON phase_attempts BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,source,revision)
  VALUES(NEW.parent_id,coalesce(NEW.subtask_id,''),'phase',NEW.phase,NEW.status,NEW.id,coalesce(NEW.commit_id,''));
END;
CREATE TRIGGER IF NOT EXISTS event_phase_state AFTER UPDATE OF status ON phase_attempts
WHEN NEW.status!=OLD.status BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,source,revision)
  VALUES(NEW.parent_id,coalesce(NEW.subtask_id,''),'phase',NEW.phase,NEW.status,NEW.id,coalesce(NEW.commit_id,''));
END;

CREATE TRIGGER IF NOT EXISTS event_question_insert AFTER INSERT ON input_requests BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,source)
  VALUES(NEW.parent_id,coalesce(NEW.subtask_id,''),'question',NEW.phase,NEW.status,NEW.id);
END;
CREATE TRIGGER IF NOT EXISTS event_question_state AFTER UPDATE OF status,discussion ON input_requests
WHEN NEW.status!=OLD.status OR NEW.discussion!=OLD.discussion BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,source)
  VALUES(NEW.parent_id,coalesce(NEW.subtask_id,''),'question',NEW.phase,
    CASE WHEN NEW.status!=OLD.status THEN NEW.status
         WHEN json_extract(NEW.discussion,'$[#-1].role')='user' THEN 'replied'
         ELSE 'open' END,NEW.id);
END;

CREATE TRIGGER IF NOT EXISTS event_merge_insert AFTER INSERT ON merge_attempts BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,status,source,revision)
  VALUES(NEW.parent_id,coalesce(NEW.subtask_id,''),'merge',NEW.status,NEW.id,NEW.landing_commit);
END;
CREATE TRIGGER IF NOT EXISTS event_merge_state AFTER UPDATE OF status ON merge_attempts
WHEN NEW.status!=OLD.status BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,status,source,revision)
  VALUES(NEW.parent_id,coalesce(NEW.subtask_id,''),'merge',NEW.status,NEW.id,NEW.landing_commit);
END;

CREATE TRIGGER IF NOT EXISTS event_publish_insert AFTER INSERT ON publications BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,status,source,revision)
  VALUES(NEW.parent_id,coalesce(nullif(NEW.work_id,NEW.parent_id),''),'publication',NEW.state,NEW.work_id,NEW.candidate);
END;
CREATE TRIGGER IF NOT EXISTS event_publish_state AFTER UPDATE OF state ON publications
WHEN NEW.state!=OLD.state BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,source,revision)
  VALUES(NEW.parent_id,coalesce(nullif(NEW.work_id,NEW.parent_id),''),'publication',
    CASE WHEN NEW.state='merging' THEN NEW.merge_method ELSE '' END,
    NEW.state,NEW.work_id,
    CASE WHEN NEW.state='rechecking' THEN NEW.revision
         WHEN NEW.state IN ('verifying','merged') THEN NEW.merge_commit
         ELSE NEW.candidate END);
END;

CREATE TRIGGER IF NOT EXISTS event_review_insert AFTER INSERT ON review_links BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,status,source)
  VALUES(NEW.parent_id,coalesce(nullif(NEW.managed_id,NEW.parent_id),''),'review',NEW.state,NEW.url);
END;
CREATE TRIGGER IF NOT EXISTS event_review_state AFTER UPDATE ON review_links
WHEN NEW.github!=OLD.github OR NEW.sync_error!=OLD.sync_error OR NEW.state!=OLD.state BEGIN
  INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,source,revision)
  VALUES(NEW.parent_id,coalesce(nullif(NEW.managed_id,NEW.parent_id),''),'review',
    CASE WHEN NEW.github='' THEN '' ELSE coalesce(json_extract(NEW.github,'$.checks'),'') END,
    CASE WHEN NEW.sync_error!='' THEN 'refresh_failed'
         WHEN NEW.github='' THEN NEW.state
         WHEN json_extract(NEW.github,'$.state')!='open' THEN json_extract(NEW.github,'$.state')
         WHEN json_extract(NEW.github,'$.mergeable')='conflicting' THEN 'conflicting'
         ELSE coalesce(nullif(json_extract(NEW.github,'$.decision'),''),'open') END,
    NEW.url,coalesce(json_extract(nullif(NEW.github,''),'$.head_commit'),''));
END;
CREATE TRIGGER IF NOT EXISTS event_review_unlink AFTER DELETE ON review_links BEGIN
  INSERT INTO activity_events(parent_id,kind,status,source)
  VALUES(OLD.parent_id,'review','unlinked',OLD.url);
END;


CREATE TRIGGER IF NOT EXISTS event_dependency_insert AFTER INSERT ON task_dependencies BEGIN
  INSERT INTO activity_events(parent_id,kind,status,source) VALUES(NEW.parent_id,'dependency','linked',NEW.required_id);
END;
CREATE TRIGGER IF NOT EXISTS event_dependency_delete AFTER DELETE ON task_dependencies BEGIN
  INSERT INTO activity_events(parent_id,kind,status,source) VALUES(OLD.parent_id,'dependency','removed',OLD.required_id);
END;
CREATE TRIGGER IF NOT EXISTS event_dependency_complete AFTER UPDATE OF status ON parents
WHEN NEW.status='complete' AND OLD.status!='complete' BEGIN
  INSERT INTO activity_events(parent_id,kind,status,source)
    SELECT d.parent_id,'dependency','merged',NEW.id FROM task_dependencies d WHERE d.required_id=NEW.id;
END;


-- Reading a recap never changes an approval. This single reading position
-- belongs to the local project, shared by its terminal and command line.
CREATE TABLE IF NOT EXISTS recap_position (
  id INTEGER PRIMARY KEY CHECK(id=1),
  seen_through INTEGER NOT NULL,
  seen_at TEXT NOT NULL
);

CREATE TRIGGER IF NOT EXISTS event_priority_initial AFTER INSERT ON parents
WHEN NEW.priority!='normal' BEGIN
  INSERT INTO activity_events(parent_id,kind,status) VALUES(NEW.id,'priority',NEW.priority);
END;
CREATE TRIGGER IF NOT EXISTS event_priority_changed AFTER UPDATE OF priority ON parents
WHEN NEW.priority!=OLD.priority BEGIN
  INSERT INTO activity_events(parent_id,kind,status) VALUES(NEW.id,'priority',NEW.priority);
END;
CREATE TRIGGER IF NOT EXISTS event_reassignment AFTER UPDATE OF config_snapshot ON parents
WHEN NEW.config_snapshot!=OLD.config_snapshot BEGIN
  INSERT INTO activity_events(parent_id,kind,status) VALUES(NEW.id,'assignee','changed');
END;
