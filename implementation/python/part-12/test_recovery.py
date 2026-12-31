"""Tests for recovery_evidence, dr_recovery_orchestrator, aws_recovery_collectors and
collect_aws_recovery_evidence. Offline: fake clients and temporary journal files."""
from datetime import datetime, timedelta, timezone

import pytest

import collect_aws_recovery_evidence as collect
from aws_recovery_collectors import (
    BackupCollector,
    CloudTrailCollector,
    CollectionError,
    DynamoDBCollector,
    KMSCollector,
    Route53Collector,
)
from dr_recovery_orchestrator import (
    FailoverRequest,
    FailoverStopped,
    StepEvidence,
    run_failover,
)
from recovery_evidence import (
    EvidenceJournal,
    EvidenceRejected,
    compute_rpo,
    compute_rto,
)

T = datetime(2026, 1, 1, 0, 0, tzinfo=timezone.utc)
ALLOWED = frozenset({"us-east-1", "us-west-2"})


def request(**overrides):
    values = dict(incident_id="INC-2026-001", operator="oncall-a", change_ref="CHG-42",
                  source_region="us-east-1", target_region="us-west-2", expected_epoch=4,
                  allowed_regions=ALLOWED)
    values.update(overrides)
    return FailoverRequest(**values)


class Adapters:
    """Records the order of calls. Any step can be made to fail."""

    def __init__(self, fail_at=None, epoch=5, drop_ref_at=None):
        self.calls = []
        self.fail_at = fail_at
        self.epoch = epoch
        self.drop_ref_at = drop_ref_at

    def _step(self, name):
        self.calls.append(name)
        if self.fail_at == name:
            raise RuntimeError(f"{name} exploded")
        ref = "" if self.drop_ref_at == name else f"ev://{name}"
        return StepEvidence(passed=True, evidence_ref=ref)

    def isolate_source(self, req):
        return self._step("isolate_source")

    def restore_data(self, req):
        return self._step("restore_data")

    def validate_target(self, req):
        return self._step("validate_target")

    def promote_authority(self, req):
        self.calls.append("promote_authority")
        return StepEvidence(passed=True, evidence_ref="ev://promote", epoch=self.epoch)

    def enable_execution(self, req, epoch):
        return self._step("enable_execution")

    def shift_traffic(self, req):
        return self._step("shift_traffic")


def test_failover_runs_steps_in_the_book_order_and_only_after_higher_epoch():
    adapters = Adapters()
    done = run_failover(request(), adapters)
    assert done == ["isolate_source", "restore_data", "validate_target", "promote_authority",
                    "enable_execution", "shift_traffic"]
    assert adapters.calls == done


def test_source_isolation_failure_stops_before_any_restore():
    adapters = Adapters(fail_at="isolate_source")
    with pytest.raises(FailoverStopped) as info:
        run_failover(request(), adapters)
    assert info.value.step == "isolate_source" and info.value.completed == []
    assert "restore_data" not in adapters.calls


def test_epoch_that_is_not_expected_plus_one_stops_before_enabling_execution():
    adapters = Adapters(epoch=9)
    with pytest.raises(FailoverStopped, match="expected_epoch \\+ 1"):
        run_failover(request(), adapters)
    assert "enable_execution" not in adapters.calls


def test_missing_evidence_reference_stops_the_sequence():
    with pytest.raises(FailoverStopped, match="missing evidence reference"):
        run_failover(request(), Adapters(drop_ref_at="restore_data"))


def test_adapter_exception_is_reported_with_completed_steps_and_no_rollback_is_attempted():
    adapters = Adapters(fail_at="validate_target")
    with pytest.raises(FailoverStopped) as info:
        run_failover(request(), adapters)
    assert info.value.completed == ["isolate_source", "restore_data"]
    assert adapters.calls[-1] == "validate_target"


@pytest.mark.parametrize("overrides", [
    {"source_region": "eu-west-1"},
    {"target_region": "us-east-1"},
    {"incident_id": "bad id!"},
    {"operator": ""},
    {"expected_epoch": -1},
])
def test_failover_request_refuses_unlisted_regions_and_invalid_identity(overrides):
    with pytest.raises(ValueError):
        request(**overrides)


def test_evidence_journal_is_hash_chained_and_detects_modification(tmp_path):
    journal = EvidenceJournal(str(tmp_path / "journal.jsonl"))
    journal.append("INC-1", "SOURCE_ISOLATION_VERIFIED", {"evidence_ref": "ev-1", "region": "us-east-1"}, T)
    journal.append("INC-1", "TRAFFIC_SHIFTED", {"evidence_ref": "ev-2", "cloudtrail_event_id": "abc"}, T)
    assert journal.verify() is True
    path = tmp_path / "journal.jsonl"
    path.write_text(path.read_text().replace('"ev-1"', '"ev-9"'))
    assert journal.verify() is False


def test_evidence_journal_refuses_unapproved_fields_and_sensitive_names(tmp_path):
    journal = EvidenceJournal(str(tmp_path / "journal.jsonl"))
    with pytest.raises(EvidenceRejected, match="unapproved"):
        journal.append("INC-1", "RESTORE_COMPLETED", {"evidence_ref": "e", "customer_name": "x"}, T)
    with pytest.raises(EvidenceRejected):
        journal.append("INC-1", "NOT_AN_EVENT", {}, T)


def test_rto_is_declaration_to_validation_and_missing_rpo_timestamps_stay_unknown():
    assert compute_rto(T, T + timedelta(minutes=45)) == 2700
    assert compute_rpo(None, T) is None
    assert compute_rpo(T, None) is None
    assert compute_rpo(T, T - timedelta(seconds=90)) == 90


class FakeCloudTrail:
    def __init__(self, fail=False):
        self.fail = fail

    def lookup_events(self, **kwargs):
        if self.fail:
            raise RuntimeError("throttled")
        return {"Events": [{"EventId": "e1", "EventName": "CreateTable", "EventTime": T,
                            "Resources": [{"ResourceName": "eaip-tasks", "ResourceType": "AWS::DynamoDB::Table"}],
                            "CloudTrailEvent": "{raw json must not be copied}"}]}


def test_cloudtrail_projection_keeps_ids_names_and_drops_raw_event_json():
    events = CloudTrailCollector(FakeCloudTrail()).events(T, T + timedelta(hours=1))
    assert events == [{"event_id": "e1", "event_name": "CreateTable",
                       "event_time": T.isoformat(), "resource_names": ["eaip-tasks"]}]


def test_collection_failure_raises_instead_of_producing_a_partial_report():
    with pytest.raises(CollectionError, match="cloudtrail lookup failed"):
        CloudTrailCollector(FakeCloudTrail(fail=True)).events(T, T + timedelta(hours=1))


class FakeDynamo:
    def describe_table(self, TableName):
        return {"Table": {"TableStatus": "ACTIVE", "SSEDescription": {"Status": "ENABLED"}}}

    def describe_continuous_backups(self, TableName):
        return {"ContinuousBackupsDescription": {"PointInTimeRecoveryDescription": {
            "PointInTimeRecoveryStatus": "ENABLED", "EarliestRestorableDateTime": T}}}


def test_dynamodb_projection_reports_pitr_and_encryption_metadata():
    table = DynamoDBCollector(FakeDynamo()).table("eaip-tasks")
    assert table["pitr_status"] == "ENABLED" and table["sse_status"] == "ENABLED"
    assert table["pitr_latest"] is None


class FakeKMS:
    def describe_key(self, KeyId):
        return {"KeyMetadata": {"KeyState": "Enabled", "KeyUsage": "GENERATE_VERIFY_MAC", "Enabled": True,
                                "Arn": "arn:aws:kms:us-east-1:111122223333:key/example"}}


def test_kms_projection_excludes_key_arn_material_and_keeps_state():
    key = KMSCollector(FakeKMS()).key("alias/eaip-context")
    assert key == {"key_id": "alias/eaip-context", "key_state": "Enabled",
                   "key_usage": "GENERATE_VERIFY_MAC", "enabled": True}


def test_backup_and_route53_projections_keep_only_identifiers_and_states():
    class Backup:
        def list_backup_jobs(self, **kwargs):
            return {"BackupJobs": [{"BackupJobId": "job-1", "State": "COMPLETED",
                                    "RecoveryPointArn": "arn:aws:backup:us-east-1:111122223333:recovery-point:rp-1"}]}

    class R53:
        def get_change(self, Id):
            return {"ChangeInfo": {"Id": Id, "Status": "INSYNC", "SubmittedAt": T}}

    assert BackupCollector(Backup()).jobs(T, T)[0]["state"] == "COMPLETED"
    assert Route53Collector(R53()).change("C1") == {"change_id": "C1", "status": "INSYNC",
                                                    "submitted_at": T.isoformat()}


def fake_clients():
    class Dummy:
        pass

    backup = type("B", (), {"list_backup_jobs": lambda self, **k: {"BackupJobs": []}})()
    r53 = type("R", (), {"get_change": lambda self, Id: {"ChangeInfo": {"Status": "INSYNC"}}})()
    return {"cloudtrail": FakeCloudTrail(), "backup": backup, "dynamodb": FakeDynamo(),
            "kms": FakeKMS(), "route53": r53}


def test_report_contains_only_the_narrow_projection_and_a_schema_version():
    report = collect.build_report(fake_clients(), T, T + timedelta(hours=2), ["eaip-tasks"],
                                  ["alias/eaip-context"], ["C1"], generated_at=T)
    assert report["schema"] == "eaip.recovery-evidence.v1"
    assert report["tables"][0]["table_name"] == "eaip-tasks"
    assert "CloudTrailEvent" not in str(report)


def test_window_longer_than_seven_days_is_refused():
    with pytest.raises(ValueError, match="7 days"):
        collect.build_report(fake_clients(), T, T + timedelta(days=8), [], [], [])


def test_timestamps_without_timezone_are_refused():
    with pytest.raises(Exception):
        collect.parse_utc("2026-01-01T00:00:00")
    assert collect.parse_utc("2026-01-01T00:00:00Z").tzinfo is not None
