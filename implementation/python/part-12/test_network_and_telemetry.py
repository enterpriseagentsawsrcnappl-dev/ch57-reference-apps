"""Tests for probe_network_paths, verify_network_security, verify_opa_authorization, telemetry,
and a --help smoke test for every command-line script in part-12. Offline only."""
import argparse
import json
import os
import socket
import subprocess
import sys

import pytest

import probe_network_paths as probe
import telemetry
import verify_network_security as vns
import verify_opa_authorization as opa

HERE = os.path.dirname(os.path.abspath(__file__))


def closed_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def test_tcp_probe_passes_for_a_listening_allowlisted_destination():
    with socket.socket() as server:
        server.bind(("127.0.0.1", 0))
        server.listen(1)
        port = server.getsockname()[1]
        result = probe.probe_allow("127.0.0.1", port, timeout=1, tcp_only=True)
    assert result["status"] == "PASS" and result["tcp"] is True


def test_deny_target_that_refuses_connections_passes_and_one_that_accepts_fails():
    refused = probe.probe_deny("127.0.0.1", closed_port(), timeout=1)
    assert refused["status"] == "PASS"
    with socket.socket() as server:
        server.bind(("127.0.0.1", 0))
        server.listen(1)
        accepted = probe.probe_deny("127.0.0.1", server.getsockname()[1], timeout=1)
    assert accepted["status"] == "FAIL"


def test_unresolvable_allow_target_fails_at_dns_without_connecting():
    result = probe.probe_allow("no-such-host.invalid", 443, timeout=1, tcp_only=True)
    assert result["status"] == "FAIL" and result["dns"] is False


def test_probe_targets_must_be_host_and_port():
    with pytest.raises(argparse.ArgumentTypeError):
        probe.parse_target("no-port")


def test_packaged_probe_config_is_read_and_its_deny_canary_is_documentation_space():
    config = probe.load_config(os.path.join(HERE, "network-path-probes.json"))
    assert config["allow"] and config["deny"]
    assert all(t.startswith("198.51.100.") for t in config["deny"])


class Ec2:
    def __init__(self, public_ip=False, igw_default=False, world_ingress=False):
        self.public_ip = public_ip
        self.igw_default = igw_default
        self.world_ingress = world_ingress

    def describe_subnets(self, SubnetIds):
        return {"Subnets": [{"SubnetId": s, "MapPublicIpOnLaunch": self.public_ip,
                             "AvailabilityZone": "us-east-1a" if i == 0 else "us-east-1b"}
                            for i, s in enumerate(SubnetIds)]}

    def describe_route_tables(self, Filters):
        routes = [{"DestinationCidrBlock": "0.0.0.0/0", "GatewayId": "igw-123"}] if self.igw_default else []
        return {"RouteTables": [{"RouteTableId": "rtb-1", "Associations": [{"SubnetId": "subnet-1"}],
                                 "Routes": routes}]}

    def describe_security_groups(self, GroupIds):
        ingress = [{"IpRanges": [{"CidrIp": "0.0.0.0/0"}]}] if self.world_ingress else [{"IpRanges": [{"CidrIp": "10.0.0.0/8"}]}]
        return {"SecurityGroups": [{"GroupId": GroupIds[0], "IpPermissions": ingress,
                                    "IpPermissionsEgress": [{"IpRanges": [{"CidrIp": "0.0.0.0/0"}]}]}]}

    def describe_vpc_endpoints(self, Filters):
        endpoints = []
        for svc, kind in vns.REQUIRED_ENDPOINTS.items():
            endpoints.append({"ServiceName": f"com.amazonaws.us-east-1.{svc}", "State": "available",
                              "VpcEndpointType": kind, "SubnetIds": ["subnet-1", "subnet-2"]})
        return {"VpcEndpoints": endpoints}

    def describe_network_interfaces(self, NetworkInterfaceIds):
        return {"NetworkInterfaces": [{"SubnetId": "subnet-1", "Groups": [{"GroupId": "sg-1"}],
                                       "Association": {}}]}

    def describe_flow_logs(self, Filters):
        return {"FlowLogs": [{"FlowLogStatus": "ACTIVE", "DeliverLogsStatus": "SUCCESS"}]}


class Ecs:
    def describe_services(self, cluster, services):
        return {"services": [{"serviceArn": services[0], "networkConfiguration": {"awsvpcConfiguration": {
            "assignPublicIp": "DISABLED", "subnets": ["subnet-1", "subnet-2"], "securityGroups": ["sg-1"]}}}]}

    def list_tasks(self, cluster, serviceName, desiredStatus):
        return {"taskArns": ["arn:task/1"]}

    def describe_tasks(self, cluster, tasks):
        return {"tasks": [{"taskArn": "arn:task/1", "attachments": [
            {"details": [{"name": "networkInterfaceId", "value": "eni-1"}]}]}]}


class CloudTrail:
    def lookup_events(self, **kwargs):
        return {"Events": []}


def verifier_args(**overrides):
    values = dict(region="us-east-1", vpc_id="vpc-1", subnet_ids=["subnet-1", "subnet-2"],
                  security_group_ids=["sg-1"], cluster_arn="arn:cluster", service_arns=["arn:service/eaip/worker"],
                  lookback_hours=1, trail_sample=5)
    values.update(overrides)
    return argparse.Namespace(**values)


def test_clean_network_configuration_produces_no_failed_checks():
    clients = {"ec2": Ec2(), "ecs": Ecs(), "cloudtrail": CloudTrail()}
    report = vns.run_checks(clients, verifier_args())
    assert report["failed"] == 0


def test_public_ip_subnet_and_internet_gateway_default_route_are_failures():
    report = vns.run_checks({"ec2": Ec2(public_ip=True, igw_default=True), "ecs": Ecs(),
                             "cloudtrail": CloudTrail()}, verifier_args())
    failed = {f["check"] for f in report["findings"] if f["status"] == "FAIL"}
    assert {"subnet.public_ip_on_launch", "route.internet_gateway_default"} <= failed


def test_world_open_ingress_fails_while_world_open_egress_only_warns():
    findings = vns.check_security_groups(Ec2(world_ingress=True), ["sg-1"])
    by_check = {f["check"]: f["status"] for f in findings}
    assert by_check["sg.world_open_ingress"] == "FAIL"
    assert by_check["sg.world_open_egress"] == "WARN"


def test_missing_required_endpoint_is_reported():
    class NoSqs(Ec2):
        def describe_vpc_endpoints(self, Filters):
            data = super().describe_vpc_endpoints(Filters)
            data["VpcEndpoints"] = [e for e in data["VpcEndpoints"] if not e["ServiceName"].endswith(".sqs")]
            return data

    findings = vns.check_endpoints(NoSqs(), "vpc-1", "us-east-1", ["subnet-1", "subnet-2"])
    assert any(f["status"] == "FAIL" and f["resource"].endswith(".sqs") for f in findings)


def test_opa_verifier_fails_closed_when_the_cli_is_absent(monkeypatch):
    monkeypatch.delenv("OPA_BIN", raising=False)
    monkeypatch.setenv("PATH", "")
    with pytest.raises(opa.OPAUnavailable):
        opa.find_opa()
    assert opa.main([]) == opa.EXIT_NO_OPA


def test_opa_summary_counts_failing_tests_from_json_output():
    stdout = json.dumps([{"name": "test_ok", "fail": False}, {"name": "test_bad", "fail": True}])
    assert opa.summarize(stdout) == {"total": 2, "failed": 1, "passed": 1}


class Runner:
    def __init__(self, version="Version: 1.23.0", tests=None, code=0):
        self.version = version
        self.tests = tests if tests is not None else json.dumps([{"name": "test_ok", "fail": False}])
        self.code = code

    def __call__(self, cmd, **kwargs):
        if cmd[1] == "version":
            return subprocess.CompletedProcess(cmd, 0, self.version, "")
        return subprocess.CompletedProcess(cmd, self.code, self.tests, "")


def test_opa_policy_tests_must_pass_on_the_pinned_version(tmp_path):
    stats = opa.run_policy_tests("opa", str(tmp_path), runner=Runner())
    assert stats["passed"] == 1
    with pytest.raises(AssertionError, match="pinned OPA"):
        opa.run_policy_tests("opa", str(tmp_path), runner=Runner(version="Version: 0.1.0"))
    with pytest.raises(AssertionError):
        opa.run_policy_tests("opa", str(tmp_path), runner=Runner(tests=json.dumps([{"fail": True}]), code=2))
    with pytest.raises(AssertionError, match="none ran"):
        opa.run_policy_tests("opa", str(tmp_path), runner=Runner(tests="[]"))


def test_telemetry_attributes_outside_the_allowlist_are_dropped():
    kept = telemetry.safe_attributes({"eaip.outcome": "SUCCEEDED", "prompt": "secret text",
                                      "tenant_id": "tenant-a", "access_token": "x"})
    assert kept == {"eaip.outcome": "SUCCEEDED"}


def test_telemetry_is_a_no_op_without_an_endpoint():
    assert telemetry.init_tracing({}) is False
    with telemetry.span("worker.execute", {"eaip.outcome": "SUCCEEDED"}) as active:
        active.set_attribute("eaip.attempt", 1)


def test_telemetry_endpoint_without_sdk_is_a_configuration_error(monkeypatch):
    def missing():
        raise ImportError("no sdk")

    monkeypatch.setattr(telemetry, "_import_sdk", missing)
    with pytest.raises(telemetry.TelemetryConfigError):
        telemetry.init_tracing({telemetry.ENDPOINT_ENV: "https://otel.internal.example:4318/v1/traces"})


CLI_SCRIPTS = [
    "worker_runtime.py", "outbox_runner.py", "collect_aws_recovery_evidence.py",
    "dr_recovery_orchestrator.py", "verify_network_security.py", "probe_network_paths.py",
    "verify_opa_authorization.py",
]


@pytest.mark.parametrize("script", CLI_SCRIPTS)
def test_every_command_line_script_prints_help_offline(script):
    proc = subprocess.run([sys.executable, os.path.join(HERE, script), "--help"],
                          capture_output=True, text=True, timeout=60)
    assert proc.returncode == 0, proc.stderr
    assert "usage:" in proc.stdout


def test_probe_cli_writes_evidence_and_exits_nonzero_on_a_failed_probe(tmp_path):
    out = tmp_path / "probes.json"
    proc = subprocess.run([sys.executable, os.path.join(HERE, "probe_network_paths.py"),
                           "--config", str(tmp_path / "missing.json"),
                           "--allow", "no-such-host.invalid:443", "--tcp-only", "--timeout", "1",
                           "--output", str(out)], capture_output=True, text=True, timeout=60)
    assert proc.returncode == 1
    assert json.loads(out.read_text())["failed"] == 1
