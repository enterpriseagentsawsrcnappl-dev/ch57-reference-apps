#!/usr/bin/env python3
"""Read-only deployed network-security verification for the EAIP workload.

Checks: subnet public-IP auto-assignment; route tables with Internet Gateway
default routes; world-open security-group ingress (FAIL) and egress (WARN);
private endpoint availability for SQS, DynamoDB, Bedrock Runtime, CloudWatch
Logs, ECR API/DKR and S3; ECS service network settings; running task ENIs
against approved subnets and security groups; VPC Flow Logs delivery; and a
bounded CloudTrail sample of EC2 network changes.

Writes a JSON evidence report and exits 1 when any check FAILs. The role needs
describe and lookup permissions only. A zero exit is not a security certification.
"""
from __future__ import annotations

import argparse
import json
import sys
from datetime import datetime, timedelta, timezone
from typing import Any

PASS, WARN, FAIL = "PASS", "WARN", "FAIL"
WORLD_CIDRS = {"0.0.0.0/0", "::/0"}
REQUIRED_ENDPOINTS = {
    "sqs": "Interface", "dynamodb": "Gateway", "bedrock-runtime": "Interface",
    "logs": "Interface", "ecr.api": "Interface", "ecr.dkr": "Interface", "s3": "Gateway",
}


def _finding(check: str, status: str, resource: str, detail: str) -> dict[str, str]:
    return {"check": check, "status": status, "resource": resource, "detail": detail}


def check_subnets(ec2: Any, subnet_ids: list[str]) -> list[dict[str, str]]:
    subnets = ec2.describe_subnets(SubnetIds=subnet_ids).get("Subnets", [])
    findings = [_finding("subnet.public_ip_on_launch", FAIL if s.get("MapPublicIpOnLaunch") else PASS,
                         s["SubnetId"], "auto-assign public IP" if s.get("MapPublicIpOnLaunch") else "disabled")
                for s in subnets]
    zones = {s.get("AvailabilityZone") for s in subnets}
    findings.append(_finding("subnet.availability_zones", PASS if len(zones) >= 2 else FAIL,
                             ",".join(subnet_ids), f"{len(zones)} distinct AZ(s)"))
    return findings


def check_routes(ec2: Any, vpc_id: str, subnet_ids: list[str]) -> list[dict[str, str]]:
    tables = ec2.describe_route_tables(Filters=[{"Name": "vpc-id", "Values": [vpc_id]}]).get("RouteTables", [])
    findings = []
    for table in tables:
        associated = {a.get("SubnetId") for a in table.get("Associations", [])}
        if not associated & set(subnet_ids):
            continue
        for route in table.get("Routes", []):
            if route.get("DestinationCidrBlock") == "0.0.0.0/0" and str(route.get("GatewayId", "")).startswith("igw-"):
                findings.append(_finding("route.internet_gateway_default", FAIL, table["RouteTableId"],
                                         "default route to an Internet Gateway"))
    if not findings:
        findings.append(_finding("route.internet_gateway_default", PASS, vpc_id, "no IGW default route on supplied subnets"))
    return findings


def check_security_groups(ec2: Any, group_ids: list[str]) -> list[dict[str, str]]:
    groups = ec2.describe_security_groups(GroupIds=group_ids).get("SecurityGroups", [])
    findings = []
    for group in groups:
        gid = group["GroupId"]
        ingress_open = any(r.get("CidrIp") in WORLD_CIDRS or r.get("CidrIpv6") in WORLD_CIDRS
                           for p in group.get("IpPermissions", []) for r in p.get("IpRanges", []) + p.get("Ipv6Ranges", []))
        egress_open = any(r.get("CidrIp") in WORLD_CIDRS or r.get("CidrIpv6") in WORLD_CIDRS
                          for p in group.get("IpPermissionsEgress", []) for r in p.get("IpRanges", []) + p.get("Ipv6Ranges", []))
        findings.append(_finding("sg.world_open_ingress", FAIL if ingress_open else PASS, gid,
                                 "ingress open to the world" if ingress_open else "no world-open ingress"))
        findings.append(_finding("sg.world_open_egress", WARN if egress_open else PASS, gid,
                                 "egress open to the world (verify NAT or egress control)" if egress_open
                                 else "no world-open egress"))
    return findings


def check_endpoints(ec2: Any, vpc_id: str, region: str, subnet_ids: list[str]) -> list[dict[str, str]]:
    endpoints = ec2.describe_vpc_endpoints(Filters=[{"Name": "vpc-id", "Values": [vpc_id]}]).get("VpcEndpoints", [])
    findings = []
    for service, kind in REQUIRED_ENDPOINTS.items():
        name = f"com.amazonaws.{region}.{service}"
        match = next((e for e in endpoints if e.get("ServiceName") == name), None)
        if match is None or match.get("State") != "available":
            findings.append(_finding("endpoint.present", FAIL, name, "no available endpoint"))
            continue
        if kind == "Interface":
            covered = set(subnet_ids) <= set(match.get("SubnetIds", []))
            detail = "covers supplied subnets" if covered else "does not cover supplied subnets"
            findings.append(_finding("endpoint.subnet_coverage", PASS if covered else FAIL, name, detail))
        else:
            findings.append(_finding("endpoint.present", PASS, name, f"{match.get('VpcEndpointType')} endpoint available"))
    return findings


def check_ecs(ecs: Any, cluster_arn: str, service_arns: list[str], subnet_ids: list[str],
              group_ids: list[str]) -> list[dict[str, str]]:
    findings = []
    services = ecs.describe_services(cluster=cluster_arn, services=service_arns).get("services", [])
    for svc in services:
        vpc = svc.get("networkConfiguration", {}).get("awsvpcConfiguration", {})
        ok = vpc.get("assignPublicIp") == "DISABLED" and set(vpc.get("subnets", [])) <= set(subnet_ids) \
            and set(vpc.get("securityGroups", [])) <= set(group_ids)
        findings.append(_finding("ecs.service_network", PASS if ok else FAIL, svc.get("serviceArn", ""),
                                 "private, approved subnets and groups" if ok else "network config not approved"))
    return findings


def check_running_tasks(ecs: Any, ec2: Any, cluster_arn: str, service_arns: list[str],
                        subnet_ids: list[str], group_ids: list[str]) -> list[dict[str, str]]:
    findings = []
    for service_arn in service_arns:
        arns = ecs.list_tasks(cluster=cluster_arn, serviceName=service_arn.split("/")[-1],
                              desiredStatus="RUNNING").get("taskArns", [])
        if not arns:
            findings.append(_finding("ecs.runtime_eni", WARN, service_arn, "no RUNNING tasks to inspect"))
            continue
        for task in ecs.describe_tasks(cluster=cluster_arn, tasks=arns).get("tasks", []):
            eni_id = next((d["value"] for a in task.get("attachments", []) for d in a.get("details", [])
                           if d.get("name") == "networkInterfaceId"), None)
            if eni_id is None:
                findings.append(_finding("ecs.runtime_eni", FAIL, task.get("taskArn", ""), "no ENI attachment"))
                continue
            eni = ec2.describe_network_interfaces(NetworkInterfaceIds=[eni_id])["NetworkInterfaces"][0]
            public = bool(eni.get("Association", {}).get("PublicIp"))
            approved = eni.get("SubnetId") in subnet_ids and \
                set(g["GroupId"] for g in eni.get("Groups", [])) <= set(group_ids) and bool(eni.get("Groups"))
            ok = not public and approved
            findings.append(_finding("ecs.runtime_eni", PASS if ok else FAIL, eni_id,
                                     "approved private ENI" if ok else "public IP or unapproved subnet/groups"))
    return findings


def check_flow_logs(ec2: Any, vpc_id: str) -> list[dict[str, str]]:
    logs = ec2.describe_flow_logs(Filters=[{"Name": "resource-id", "Values": [vpc_id]}]).get("FlowLogs", [])
    ok = any(f.get("FlowLogStatus") == "ACTIVE" and f.get("DeliverLogsStatus") == "SUCCESS" for f in logs)
    return [_finding("flowlogs.active", PASS if ok else FAIL, vpc_id,
                     "active with successful delivery" if ok else "no active Flow Log with successful delivery")]


def check_cloudtrail(cloudtrail: Any, lookback_hours: int, max_results: int) -> list[dict[str, str]]:
    end = datetime.now(timezone.utc)
    events = cloudtrail.lookup_events(
        LookupAttributes=[{"AttributeKey": "EventSource", "AttributeValue": "ec2.amazonaws.com"}],
        StartTime=end - timedelta(hours=lookback_hours), EndTime=end, MaxResults=max_results,
    ).get("Events", [])
    return [_finding("cloudtrail.ec2_network_changes", WARN if events else PASS, e.get("EventId", ""),
                     str(e.get("EventName", ""))) for e in events]


def run_checks(clients: dict[str, Any], args: argparse.Namespace) -> dict[str, Any]:
    ec2, ecs, cloudtrail = clients["ec2"], clients["ecs"], clients["cloudtrail"]
    findings = []
    findings += check_subnets(ec2, args.subnet_ids)
    findings += check_routes(ec2, args.vpc_id, args.subnet_ids)
    findings += check_security_groups(ec2, args.security_group_ids)
    findings += check_endpoints(ec2, args.vpc_id, args.region, args.subnet_ids)
    if args.cluster_arn and args.service_arns:
        findings += check_ecs(ecs, args.cluster_arn, args.service_arns, args.subnet_ids, args.security_group_ids)
        findings += check_running_tasks(ecs, ec2, args.cluster_arn, args.service_arns,
                                        args.subnet_ids, args.security_group_ids)
    findings += check_flow_logs(ec2, args.vpc_id)
    findings += check_cloudtrail(cloudtrail, args.lookback_hours, args.trail_sample)
    failed = sum(1 for f in findings if f["status"] == FAIL)
    return {"generated_at": datetime.now(timezone.utc).isoformat(), "region": args.region,
            "failed": failed, "findings": findings}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Read-only network-security verification for EAIP.")
    parser.add_argument("--region", required=True)
    parser.add_argument("--vpc-id", required=True)
    parser.add_argument("--subnet-ids", nargs="+", required=True)
    parser.add_argument("--security-group-ids", nargs="+", required=True)
    parser.add_argument("--cluster-arn")
    parser.add_argument("--service-arns", nargs="*", default=[])
    parser.add_argument("--lookback-hours", type=int, default=24)
    parser.add_argument("--trail-sample", type=int, default=20, help="bounded CloudTrail sample size")
    parser.add_argument("--output", default="network-security-evidence.json")
    args = parser.parse_args(argv)
    if len(args.subnet_ids) < 2:
        parser.error("at least two distinct subnet IDs are required")

    import boto3
    clients = {name: boto3.client(name, region_name=args.region) for name in ("ec2", "ecs", "cloudtrail")}
    report = run_checks(clients, args)
    with open(args.output, "w", encoding="utf-8") as handle:
        json.dump(report, handle, indent=2, sort_keys=True)
    print(json.dumps({"failed": report["failed"], "output": args.output}))
    return 1 if report["failed"] else 0


if __name__ == "__main__":
    sys.exit(main())
