#!/usr/bin/env python3
"""Generates the rack PDU OID maps in deploy/maps/snmp from the vendors' MIBs.

    python3 tools/gen_pdu_maps.py /path/to/compiled-json

The argument is a directory of MIBs compiled to JSON with pysmi 2.0
(mibdump --generate-mib-texts --destination-format json). Every OID, column
number and enumeration below is taken from that JSON by object name; this
script only says which objects to publish, under which quantity, and in
which unit. The units and scales follow each object's DESCRIPTION or UNITS
clause, quoted in the comment next to it.

MIB sources (LibreNMS mirror, pinned commits):
  PowerNet-MIB   librenms d8499f648b57beafbd25f87f93697842a22e7dd4 mibs/apc/PowerNet-MIB (v4.5.8)
  EATON-EPDU-MIB librenms 63114199279d01a8bd480a60ff0a78ec6417e740 mibs/eaton/EATON-EPDU-MIB (202303311500Z)
  PDU2-MIB       librenms 171a564a1454838e80a41accc67ab89fc61b28d6 mibs/raritan/PDU2-MIB (202410070000Z)
  Sentry4-MIB    librenms 9db9e2187f6679297cefe80d00d99013c3c18e50 mibs/sentry/Sentry4-MIB (202303101100Z)
  VERTIV-V5-MIB  librenms 10cd8b5674e5641ef03ad9b859426c714718bc0d mibs/vertiv/VERTIV-V5-MIB (202007200000Z)
  CPS-MIB        librenms 46762206ff3b6707898ae46f4ee865bd4abb9467 mibs/cyberpower/CPS-MIB (v2.13)
"""
import json
import os
import sys

SRC = {
    "PowerNet-MIB": "PowerNet-MIB 4.5.8 (LibreNMS d8499f64, mibs/apc/PowerNet-MIB)",
    "EATON-EPDU-MIB": "EATON-EPDU-MIB 202303311500Z (LibreNMS 63114199, mibs/eaton/EATON-EPDU-MIB)",
    "PDU2-MIB": "PDU2-MIB 202410070000Z (LibreNMS 171a564a, mibs/raritan/PDU2-MIB)",
    "Sentry4-MIB": "Sentry4-MIB 202303101100Z (LibreNMS 9db9e218, mibs/sentry/Sentry4-MIB)",
    "VERTIV-V5-MIB": "VERTIV-V5-MIB 202007200000Z (LibreNMS 10cd8b56, mibs/vertiv/VERTIV-V5-MIB)",
    "CPS-MIB": "CPS-MIB 2.13 (LibreNMS 46762206, mibs/cyberpower/CPS-MIB)",
}

mibs = {}


def load(name):
    if name not in mibs:
        mibs[name] = json.load(open(os.path.join(sys.argv[1], name + ".json")))
    return mibs[name]


def obj(mib, name):
    d = load(mib)
    if name not in d:
        raise SystemExit("%s: no object %s" % (mib, name))
    return d[name]


def oid(mib, name):
    return obj(mib, name)["oid"]


def column(mib, entry, name):
    e, c = oid(mib, entry), oid(mib, name)
    if not c.startswith(e + ".") or obj(mib, name).get("nodetype") != "column":
        raise SystemExit("%s: %s is not a column of %s" % (mib, name, entry))
    return int(c[len(e) + 1:])


def enum(mib, name):
    syn = obj(mib, name)["syntax"]
    cons = syn.get("constraints", {}).get("enumeration")
    if cons is None:
        tc = load(mib).get(syn["type"])
        if tc is None:
            raise SystemExit("%s: %s has no enumeration" % (mib, name))
        cons = tc["type"]["constraints"]["enumeration"]
    return dict(sorted((v, k) for k, v in cons.items()))


def enum_value(mib, name, symbol):
    for v, s in enum(mib, name).items():
        if s == symbol:
            return v
    raise SystemExit("%s: %s has no %s" % (mib, name, symbol))


def flow(d):
    return "{ " + ", ".join("%s: %s" % (k, v) for k, v in d.items()) + " }"


def states_yaml(states):
    return "{ " + ", ".join("%d: %s" % (k, v) for k, v in states.items()) + " }"


class Map:
    def __init__(self, mib, model, note):
        self.mib, self.model, self.note = mib, model, note
        self.points, self.tables = [], []

    def point(self, name, quantity, label, unit="", scale=None, typ=None, comment="", suffix=".0", extra=None):
        s = "  - quantity: %s\n    name: %s\n    oid: %s%s # %s%s\n" % (
            quantity, label, oid(self.mib, name), suffix, name, (", " + comment) if comment else "")
        if unit:
            s += '    unit: "%s"\n' % unit
        if typ:
            s += "    type: %s\n" % typ
        if scale is not None:
            s += "    scale: %s\n" % scale
        for k, v in (extra or {}).items():
            s += "    %s: %s\n" % (k, v)
        self.points.append(s)

    def table(self, name, entry, walk, columns, label=None, label_index=None, where=None, note=""):
        m = self.mib
        s = "  - name: %s%s\n    entry: %s # %s\n    walk: %d # %s\n" % (
            name, (" # " + note) if note else "", oid(m, entry), entry, column(m, entry, walk), walk)
        if where:
            s += "    where: %s\n" % flow(where)
        if label:
            lm, ln = label
            s += "    label: %s # %s\n" % (oid(lm, ln), ln)
            if label_index:
                s += "    label_index: [%s]\n" % ", ".join(str(i) for i in label_index)
        s += "    columns:\n"
        for c in columns:
            s += "      - column: %d # %s%s\n" % (column(m, entry, c["object"]), c["object"],
                                                 (", " + c["comment"]) if c.get("comment") else "")
            for k in ("quantity", "name"):
                s += "        %s: \"%s\"\n" % (k, c[k])
            if c.get("unit"):
                s += '        unit: "%s"\n' % c["unit"]
            if c.get("type"):
                s += "        type: %s\n" % c["type"]
                if c["type"] == "enum":
                    s += "        states: %s\n" % states_yaml(enum(m, c["object"]))
                if c["type"] == "bool":
                    s += "        true: [%s]\n" % ", ".join(str(enum_value(m, c["object"], t)) for t in c["true"])
            if c.get("scale") is not None:
                s += "        scale: %s\n" % c["scale"]
            if c.get("where"):
                s += "        where: %s\n" % flow(c["where"])
            if c.get("invalid") is not None:
                s += "        invalid: [%s]\n" % ", ".join(str(v) for v in c["invalid"])
            if c.get("invalid_below") is not None:
                s += "        invalid_below: %s\n" % c["invalid_below"]
            if c.get("digits"):
                dm, dn = c["digits"]
                s += "        digits: %s # %s\n" % (oid(dm, dn), dn)
            if c.get("fahrenheit"):
                fm, fn, idx, sym = c["fahrenheit"]
                s += "        fahrenheit: { oid: %s, index: [%s], value: %d } # %s %s\n" % (
                    oid(fm, fn), ", ".join(str(i) for i in idx), enum_value(fm, fn, sym), fn, sym)
            if c.get("require"):
                s += "        require:\n"
            for rm, rn, idx, syms in c.get("require", []):
                vals = [enum_value(rm, rn, x) if isinstance(x, str) else x for x in syms]
                s += "          - { oid: %s, index: [%s], equals: [%s] } # %s %s\n" % (
                    oid(rm, rn), ", ".join(str(i) for i in idx), ", ".join(str(v) for v in vals), rn, " or ".join(str(x) for x in syms))
        self.tables.append(s)

    def write(self, path, header):
        out = header.rstrip() + "\n"
        out += "model: %s\nsource: \"%s\"\n" % (self.model, SRC[self.mib])
        if self.note:
            out += "note: \"%s\"\n" % self.note
        if self.points:
            out += "points:\n" + "".join(self.points)
        out += "tables:\n" + "".join(self.tables)
        open(path, "w").write(out)


def col(obj_, quantity, name, unit="", scale=None, **kw):
    d = {"object": obj_, "quantity": quantity, "name": name, "unit": unit, "scale": scale}
    d.update(kw)
    return d


NONNEG = {"invalid_below": 0}  # the MIB ranges start at -1 for "not available"


def apc():
    M = "PowerNet-MIB"
    m = Map(M, "APC/Schneider rack PDU, rPDU2 (PowerNet-MIB)",
            "rPDU2 tables number their rows across a daisy-chained (NPS) group; the Module column says which PDU.")
    m.point("rPDU2GroupTotalPower", "group.power", "Group total power", "kW", 0.01, comment='"in hundredths of kilowatts"')
    m.point("rPDU2GroupTotalEnergy", "group.energy", "Group total energy", "kWh", 0.1, comment='"in tenths of kilowatt-hours"')
    m.table("pdus", "rPDU2DeviceStatusEntry", "rPDU2DeviceStatusIndex", [
        col("rPDU2DeviceStatusPower", "pdu{1}.power", "{label} power", "kW", 0.01, invalid=[-1], comment='"in hundredths of kilowatts", -1 if unsupported'),
        col("rPDU2DeviceStatusApparentPower", "pdu{1}.apparent_power", "{label} apparent power", "kVA", 0.01, invalid=[-1], comment='"in hundredths of kiloVoltAmps"'),
        col("rPDU2DeviceStatusPowerFactor", "pdu{1}.power_factor", "{label} power factor", "", 0.01, invalid=[-1], comment='"in hundredths"'),
        col("rPDU2DeviceStatusEnergy", "pdu{1}.energy", "{label} energy", "kWh", 0.1, invalid=[-1], comment='"in tenths of kilowatt-hours", user resettable'),
        col("rPDU2DeviceStatusLoadState", "pdu{1}.load_state", "{label} load state", type="enum"),
        col("rPDU2DeviceStatusLoadState", "pdu{1}.overload", "{label} overload", type="bool", true=["overload"]),
    ], label=(M, "rPDU2DeviceStatusName"))
    m.table("phases", "rPDU2PhaseStatusEntry", "rPDU2PhaseStatusIndex", [
        col("rPDU2PhaseStatusCurrent", "phase{1}.current", "Phase {label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("rPDU2PhaseStatusVoltage", "phase{1}.voltage", "Phase {label} voltage", "V", invalid=[-1], comment='"in Volts"'),
        col("rPDU2PhaseStatusPower", "phase{1}.power", "Phase {label} power", "kW", 0.01, invalid=[-1], comment='"in hundredths of kilowatts"'),
        col("rPDU2PhaseStatusApparentPower", "phase{1}.apparent_power", "Phase {label} apparent power", "kVA", 0.01, invalid=[-1]),
        col("rPDU2PhaseStatusPowerFactor", "phase{1}.power_factor", "Phase {label} power factor", "", 0.01, invalid=[-1], comment='"in hundredths"'),
        col("rPDU2PhaseStatusLoadState", "phase{1}.load_state", "Phase {label} load state", type="enum"),
        col("rPDU2PhaseStatusLoadState", "phase{1}.overload", "Phase {label} overload", type="bool", true=["overload"]),
    ], label=(M, "rPDU2PhaseStatusNumber"))
    m.table("banks", "rPDU2BankStatusEntry", "rPDU2BankStatusIndex", [
        col("rPDU2BankStatusCurrent", "bank{1}.current", "Bank {label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("rPDU2BankStatusLoadState", "bank{1}.load_state", "Bank {label} load state", type="enum"),
        col("rPDU2BankStatusLoadState", "bank{1}.overload", "Bank {label} overload", type="bool", true=["overload"]),
    ], label=(M, "rPDU2BankStatusNumber"))
    m.table("metered outlets", "rPDU2OutletMeteredStatusEntry", "rPDU2OutletMeteredStatusIndex", [
        col("rPDU2OutletMeteredStatusCurrent", "outlet{1}.current", "Outlet {label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("rPDU2OutletMeteredStatusEnergy", "outlet{1}.energy", "Outlet {label} energy", "kWh", 0.1, comment='"in tenths of kilowatt-hours"'),
        col("rPDU2OutletMeteredStatusState", "outlet{1}.load_state", "Outlet {label} load state", type="enum"),
    ], label=(M, "rPDU2OutletMeteredStatusName"),
        note="rPDU2OutletMeteredStatusPower states no unit, so it is left out")
    m.table("switched outlets", "rPDU2OutletSwitchedStatusEntry", "rPDU2OutletSwitchedStatusIndex", [
        col("rPDU2OutletSwitchedStatusState", "outlet{1}.on", "Outlet {label} on", type="bool", true=["on"]),
    ], label=(M, "rPDU2OutletSwitchedStatusName"))
    m.table("probes", "rPDU2SensorTempHumidityStatusEntry", "rPDU2SensorTempHumidityStatusIndex", [
        col("rPDU2SensorTempHumidityStatusTempC", "probe{1}.temperature", "{label} temperature", "°C", 0.1, comment='"in tenths of degrees Celsius"',
            require=[(M, "rPDU2SensorTempHumidityStatusType", [1], ["temperatureOnly", "temperatureHumidity"])]),
        col("rPDU2SensorTempHumidityStatusRelativeHumidity", "probe{1}.humidity", "{label} humidity", "%", comment='"in percent relative humidity"',
            require=[(M, "rPDU2SensorTempHumidityStatusType", [1], ["temperatureHumidity"])]),
        col("rPDU2SensorTempHumidityStatusTempStatus", "probe{1}.temperature_status", "{label} temperature status", type="enum"),
    ], label=(M, "rPDU2SensorTempHumidityStatusName"))
    return m


def eaton():
    M = "EATON-EPDU-MIB"
    m = Map(M, "Eaton ePDU (EATON-EPDU-MIB)",
            "Rows are indexed by the strapping (daisy-chain) index, then the input, group or outlet; this map reads unit 0, the host. Copy it and change where: {1: n} for unit n.")
    u = {1: 0}
    temp_scale = (M, "temperatureScale", [1], "fahrenheit")
    m.table("input totals", "inputTotalPowerEntry", "inputTotalWatts", [
        col("inputTotalWatts", "input{2}.power", "Input {2} power", "kW", 0.001, **NONNEG, comment='"Units are Watts"'),
        col("inputTotalVA", "input{2}.apparent_power", "Input {2} apparent power", "kVA", 0.001, **NONNEG, comment='"Units are VA"'),
        col("inputTotalWh", "input{2}.energy", "Input {2} energy", "kWh", 0.001, comment='"Units are Watt-hours", resettable'),
        col("inputTotalPowerFactor", "input{2}.power_factor", "Input {2} power factor", "", 0.001, **NONNEG, comment='"Units are in thousandths"'),
    ], where=u)
    m.table("input voltages", "inputVoltageEntry", "inputVoltageMeasType", [
        col("inputVoltage", "input{2}.voltage_{3}", "Input {2} voltage {3}", "V", 0.001, comment='"Units are millivolts"'),
        col("inputVoltageThStatus", "input{2}.voltage_{3}_status", "Input {2} voltage {3} status", type="enum"),
    ], where=u)
    m.table("input currents", "inputCurrentEntry", "inputCurrentMeasType", [
        col("inputCurrent", "input{2}.current_{3}", "Input {2} current {3}", "A", 0.001, comment='"Units are milliamps"'),
        col("inputCurrentPercentLoad", "input{2}.load_{3}", "Input {2} load {3}", "%", comment='"Units are percentage"'),
        col("inputCurrentThStatus", "input{2}.current_{3}_status", "Input {2} current {3} status", type="enum"),
    ], where=u)
    m.table("groups", "groupEntry", "groupID", [
        col("groupBreakerStatus", "group{2}.breaker", "Group {label} breaker", type="enum"),
    ], label=(M, "groupName"), where=u)
    m.table("group currents", "groupCurrentEntry", "groupCurrent", [
        col("groupCurrent", "group{2}.current", "Group {label} current", "A", 0.001, comment='"Units are milliamps"'),
        col("groupCurrentPercentLoad", "group{2}.load", "Group {label} load", "%"),
    ], label=(M, "groupName"), where=u)
    m.table("group power", "groupPowerEntry", "groupWatts", [
        col("groupWatts", "group{2}.power", "Group {label} power", "kW", 0.001, **NONNEG, comment='"Units are Watts"'),
        col("groupWh", "group{2}.energy", "Group {label} energy", "kWh", 0.001, comment='"Units are Watt-hours"'),
    ], label=(M, "groupName"), where=u)
    m.table("outlet currents", "outletCurrentEntry", "outletCurrent", [
        col("outletCurrent", "outlet{2}.current", "Outlet {label} current", "A", 0.001, comment='"Units are milliamps", AM units only'),
    ], label=(M, "outletName"), where=u)
    m.table("outlet power", "outletPowerEntry", "outletWatts", [
        col("outletWatts", "outlet{2}.power", "Outlet {label} power", "kW", 0.001, **NONNEG, comment='"Units are Watts"'),
        col("outletWh", "outlet{2}.energy", "Outlet {label} energy", "kWh", 0.001, comment='"Units are Watt-hours"'),
    ], label=(M, "outletName"), where=u)
    m.table("outlet switches", "outletControlEntry", "outletControlStatus", [
        col("outletControlStatus", "outlet{2}.state", "Outlet {label} state", type="enum"),
        col("outletControlStatus", "outlet{2}.on", "Outlet {label} on", type="bool", true=["on"]),
    ], label=(M, "outletName"), where=u)
    m.table("temperature probes", "temperatureEntry", "temperatureProbeStatus", [
        col("temperatureValue", "probe{2}.temperature", "{label} temperature", "°C", 0.1,
            comment='"tenths of a degree according to the scale specified by temperatureScale"',
            fahrenheit=temp_scale, require=[(M, "temperatureProbeStatus", [1, 2], ["connected"])]),
    ], label=(M, "temperatureName"), where=u)
    m.table("humidity probes", "humidityEntry", "humidityProbeStatus", [
        col("humidityValue", "probe{2}.humidity", "{label} humidity", "%", 0.1, comment='"tenths of a percent relative humidity"',
            require=[(M, "humidityProbeStatus", [1, 2], ["connected"])]),
    ], label=(M, "humidityName"), where=u)
    return m


def raritan():
    M = "PDU2-MIB"
    m = Map(M, "Raritan PX2/PX3 and ServerTech PRO3X/PRO4X (PDU2-MIB)",
            "A reading is the Value column divided by 10 to the power of the matching DecimalDigits, at the same index. pduId is 1 unless PDUs are linked; this map reads PDU 1.")
    st = lambda s: enum_value(M, "sensorType", s)
    avail = lambda tbl: [(M, tbl, [1, 2, 3], [1])]  # TruthValue true(1)
    d_in = (M, "inletSensorDecimalDigits")
    m.table("inlet sensors", "inletSensorMeasurementsEntry", "measurementsInletSensorIsAvailable", [
        col("measurementsInletSensorValue", "inlet{2}.current", "Inlet {2} current", "A", where={3: st("rmsCurrent")}, digits=d_in, require=avail("measurementsInletSensorIsAvailable")),
        col("measurementsInletSensorValue", "inlet{2}.voltage", "Inlet {2} voltage", "V", where={3: st("rmsVoltage")}, digits=d_in, require=avail("measurementsInletSensorIsAvailable")),
        col("measurementsInletSensorValue", "inlet{2}.power", "Inlet {2} power", "kW", 0.001, where={3: st("activePower")}, digits=d_in, require=avail("measurementsInletSensorIsAvailable"), comment="W"),
        col("measurementsInletSensorValue", "inlet{2}.apparent_power", "Inlet {2} apparent power", "kVA", 0.001, where={3: st("apparentPower")}, digits=d_in, require=avail("measurementsInletSensorIsAvailable"), comment="VA"),
        col("measurementsInletSensorValue", "inlet{2}.power_factor", "Inlet {2} power factor", "", where={3: st("powerFactor")}, digits=d_in, require=avail("measurementsInletSensorIsAvailable")),
        col("measurementsInletSensorValue", "inlet{2}.energy", "Inlet {2} energy", "kWh", 0.001, where={3: st("activeEnergy")}, digits=d_in, require=avail("measurementsInletSensorIsAvailable"), comment="Wh"),
    ], where={1: 1})
    m.table("inlet poles", "inletPoleSensorMeasurementsEntry", "measurementsInletPoleSensorIsAvailable", [
        col("measurementsInletPoleSensorValue", "inlet{2}.pole{3}.current", "Inlet {2} pole {3} current", "A", where={4: st("rmsCurrent")},
            digits=(M, "inletPoleSensorDecimalDigits"), require=[(M, "measurementsInletPoleSensorIsAvailable", [1, 2, 3, 4], [1])]),
    ], where={1: 1})
    m.table("overcurrent protectors", "overCurrentProtectorSensorMeasurementsEntry", "measurementsOverCurrentProtectorSensorIsAvailable", [
        col("measurementsOverCurrentProtectorSensorValue", "ocp{2}.current", "{label} current", "A", where={3: st("rmsCurrent")},
            digits=(M, "overCurrentProtectorSensorDecimalDigits"), require=avail("measurementsOverCurrentProtectorSensorIsAvailable")),
        col("measurementsOverCurrentProtectorSensorState", "ocp{2}.trip_state", "{label} trip sensor", type="enum", where={3: st("trip")},
            require=avail("measurementsOverCurrentProtectorSensorIsAvailable")),
    ], label=(M, "overCurrentProtectorLabel"), label_index=[1, 2], where={1: 1})
    d_out = (M, "outletSensorDecimalDigits")
    m.table("outlet sensors", "outletSensorMeasurementsEntry", "measurementsOutletSensorIsAvailable", [
        col("measurementsOutletSensorValue", "outlet{2}.current", "Outlet {label} current", "A", where={3: st("rmsCurrent")}, digits=d_out, require=avail("measurementsOutletSensorIsAvailable")),
        col("measurementsOutletSensorValue", "outlet{2}.power", "Outlet {label} power", "kW", 0.001, where={3: st("activePower")}, digits=d_out, require=avail("measurementsOutletSensorIsAvailable"), comment="W"),
        col("measurementsOutletSensorValue", "outlet{2}.energy", "Outlet {label} energy", "kWh", 0.001, where={3: st("activeEnergy")}, digits=d_out, require=avail("measurementsOutletSensorIsAvailable"), comment="Wh"),
        col("measurementsOutletSensorState", "outlet{2}.on", "Outlet {label} on", type="bool", true=["on"], where={3: st("onOff")}, require=avail("measurementsOutletSensorIsAvailable")),
    ], label=(M, "outletName"), label_index=[1, 2], where={1: 1})
    ext_type = lambda s: [(M, "externalSensorType", [1, 2], [s])]
    m.table("external sensors", "externalSensorMeasurementsEntry", "measurementsExternalSensorIsAvailable", [
        col("measurementsExternalSensorValue", "sensor{2}.temperature", "{label} temperature", "°C", digits=(M, "externalSensorDecimalDigits"),
            fahrenheit=(M, "externalSensorUnits", [1, 2], "degreeF"), require=ext_type("temperature") + [(M, "measurementsExternalSensorIsAvailable", [1, 2], [1])]),
        col("measurementsExternalSensorValue", "sensor{2}.humidity", "{label} humidity", "%", digits=(M, "externalSensorDecimalDigits"),
            require=ext_type("humidity") + [(M, "measurementsExternalSensorIsAvailable", [1, 2], [1])]),
    ], label=(M, "externalSensorName"), label_index=[1, 2], where={1: 1})
    return m


def sentry():
    M = "Sentry4-MIB"
    m = Map(M, "Server Technology Sentry PRO1/PRO2 (Sentry4-MIB)",
            "Rows are indexed by unit (A-F = 1-6), input cord, then line, phase, branch or outlet; this map reads unit A. Negative readings, which the MIB's ranges allow, mean no reading.")
    a = {1: 1}
    m.table("input cords", "st4InputCordMonitorEntry", "st4InputCordState", [
        col("st4InputCordActivePower", "cord{2}.power", "Cord {label} power", "kW", 0.001, **NONNEG, comment='UNITS "Watts"'),
        col("st4InputCordApparentPower", "cord{2}.apparent_power", "Cord {label} apparent power", "kVA", 0.001, **NONNEG, comment='UNITS "Volt-Amps"'),
        col("st4InputCordPowerFactor", "cord{2}.power_factor", "Cord {label} power factor", "", 0.01, **NONNEG, comment='UNITS "hundredths"'),
        col("st4InputCordEnergy", "cord{2}.energy", "Cord {label} energy", "kWh", 0.1, **NONNEG, comment='UNITS "tenth Kilowatt-Hours"'),
        col("st4InputCordStatus", "cord{2}.status", "Cord {label} status", type="enum"),
    ], label=(M, "st4InputCordName"), where=a)
    m.table("lines", "st4LineMonitorEntry", "st4LineState", [
        col("st4LineCurrent", "cord{2}.line{3}.current", "{label} current", "A", 0.01, **NONNEG, comment='UNITS "hundredth Amps"'),
        col("st4LineStatus", "cord{2}.line{3}.status", "{label} status", type="enum"),
    ], label=(M, "st4LineLabel"), where=a)
    m.table("phases", "st4PhaseMonitorEntry", "st4PhaseState", [
        col("st4PhaseVoltage", "cord{2}.phase{3}.voltage", "{label} voltage", "V", 0.1, **NONNEG, comment='UNITS "tenth Volts"'),
        col("st4PhaseCurrent", "cord{2}.phase{3}.current", "{label} current", "A", 0.01, **NONNEG, comment='UNITS "hundredth Amps"'),
        col("st4PhaseActivePower", "cord{2}.phase{3}.power", "{label} power", "kW", 0.001, **NONNEG, comment='UNITS "Watts"'),
        col("st4PhasePowerFactor", "cord{2}.phase{3}.power_factor", "{label} power factor", "", 0.01, **NONNEG),
        col("st4PhaseEnergy", "cord{2}.phase{3}.energy", "{label} energy", "kWh", 0.1, **NONNEG, comment='UNITS "tenth Kilowatt-Hours"'),
    ], label=(M, "st4PhaseLabel"), where=a)
    m.table("branches", "st4BranchMonitorEntry", "st4BranchState", [
        col("st4BranchCurrent", "cord{2}.branch{3}.current", "{label} current", "A", 0.01, **NONNEG, comment='UNITS "hundredth Amps"'),
        col("st4BranchStatus", "cord{2}.branch{3}.status", "{label} status", type="enum"),
    ], label=(M, "st4BranchLabel"), where=a)
    m.table("outlets", "st4OutletMonitorEntry", "st4OutletState", [
        col("st4OutletCurrent", "cord{2}.outlet{3}.current", "Outlet {label} current", "A", 0.01, **NONNEG, comment='UNITS "hundredth Amps"'),
        col("st4OutletActivePower", "cord{2}.outlet{3}.power", "Outlet {label} power", "kW", 0.001, **NONNEG, comment='UNITS "Watts"'),
        col("st4OutletEnergy", "cord{2}.outlet{3}.energy", "Outlet {label} energy", "kWh", 0.001, **NONNEG, comment='UNITS "Watt-Hours"'),
        col("st4OutletState", "cord{2}.outlet{3}.on", "Outlet {label} on", type="bool", true=["on"]),
    ], label=(M, "st4OutletName"), where=a)
    m.table("temperature probes", "st4TempSensorMonitorEntry", "st4TempSensorStatus", [
        col("st4TempSensorValue", "probe{2}.temperature", "{label} temperature", "°C", 0.1, invalid=[-410],
            comment='UNITS "tenth degrees", -410 is invalid', fahrenheit=(M, "st4TempSensorScale", [], "fahrenheit")),
        col("st4TempSensorStatus", "probe{2}.temperature_status", "{label} status", type="enum"),
    ], label=(M, "st4TempSensorName"), where=a)
    m.table("humidity probes", "st4HumidSensorMonitorEntry", "st4HumidSensorStatus", [
        col("st4HumidSensorValue", "probe{2}.humidity", "{label} humidity", "%", **NONNEG, comment='UNITS "percentage relative humidity"'),
    ], label=(M, "st4HumidSensorName"), where=a)
    return m


def vertiv():
    M = "VERTIV-V5-MIB"
    m = Map(M, "Vertiv/Geist rack PDU (VERTIV-V5-MIB)",
            "Each table has one integer index; for several linked PDUs the MIB does not say which rows belong to which PDU.")
    f = (M, "temperatureUnits", [], "fahrenheit")
    m.table("pdus", "pduMainEntry", "pduMainName", [
        col("pduTotalRealPower", "pdu{1}.power", "{label} power", "kW", 0.001, comment='UNITS "watts"'),
        col("pduTotalApparentPower", "pdu{1}.apparent_power", "{label} apparent power", "kVA", 0.001, comment='UNITS "volt-amps"'),
        col("pduTotalPowerFactor", "pdu{1}.power_factor", "{label} power factor", "", 0.01, comment='UNITS "%"'),
        col("pduTotalEnergy", "pdu{1}.energy", "{label} energy", "kWh", 0.001, comment='UNITS "watt-hours"'),
    ], label=(M, "pduMainName"))
    m.table("phases", "pduPhaseEntry", "pduPhaseName", [
        col("pduPhaseVoltage", "phase{1}.voltage", "Phase {label} voltage", "V", 0.1, comment='UNITS "decivolts (rms)"'),
        col("pduPhaseCurrent", "phase{1}.current", "Phase {label} current", "A", 0.01, comment='UNITS "centiamps (rms)"'),
        col("pduPhaseRealPower", "phase{1}.power", "Phase {label} power", "kW", 0.001, comment='UNITS "watts"'),
        col("pduPhasePowerFactor", "phase{1}.power_factor", "Phase {label} power factor", "", 0.01, comment='UNITS "%"'),
        col("pduPhaseEnergy", "phase{1}.energy", "Phase {label} energy", "kWh", 0.001, comment='UNITS "watt-hours"'),
    ], label=(M, "pduPhaseName"))
    m.table("lines", "pduLineEntry", "pduLineName", [
        col("pduLineCurrent", "line{1}.current", "Line {label} current", "A", 0.01, comment='UNITS "centiamps (rms)"'),
    ], label=(M, "pduLineName"))
    m.table("breakers", "pduBreakerEntry", "pduBreakerName", [
        col("pduBreakerCurrent", "breaker{1}.current", "Breaker {label} current", "A", 0.01, comment='UNITS "centiamps (rms)"'),
    ], label=(M, "pduBreakerName"))
    m.table("switched outlets", "pduOutletSwitchEntry", "pduOutletSwitchName", [
        col("pduOutletSwitchState", "outlet{1}.state", "Outlet {label} state", type="enum"),
        col("pduOutletSwitchState", "outlet{1}.on", "Outlet {label} on", type="bool", true=["on"]),
    ], label=(M, "pduOutletSwitchName"))
    m.table("metered outlets", "pduOutletMeterEntry", "pduOutletMeterName", [
        col("pduOutletMeterCurrent", "outlet{1}.current", "Outlet {label} current", "A", 0.01, comment='UNITS "centiamps (rms)"'),
        col("pduOutletMeterRealPower", "outlet{1}.power", "Outlet {label} power", "kW", 0.001, comment='UNITS "watts"'),
        col("pduOutletMeterEnergy", "outlet{1}.energy", "Outlet {label} energy", "kWh", 0.001, comment='UNITS "watt-hours"'),
    ], label=(M, "pduOutletMeterName"))
    m.table("temperature sensors", "tempSensorEntry", "tempSensorSerial", [
        col("tempSensorTemp", "temp{1}.temperature", "{label} temperature", "°C", 0.1, comment='UNITS "decidegrees"', fahrenheit=f,
            require=[(M, "tempSensorAvail", [1], [1])]),
    ], label=(M, "tempSensorLabel"))
    m.table("temperature-humidity sensors", "thdSensorEntry", "thdSensorSerial", [
        col("thdSensorTemp", "thd{1}.temperature", "{label} temperature", "°C", 0.1, comment='UNITS "decidegrees"', fahrenheit=f,
            require=[(M, "thdSensorAvail", [1], [1])]),
        col("thdSensorHumidity", "thd{1}.humidity", "{label} humidity", "%", comment='UNITS "%"', require=[(M, "thdSensorAvail", [1], [1])]),
    ], label=(M, "thdSensorLabel"))
    return m


def cyberpower():
    M = "CPS-MIB"
    m = Map(M, "CyberPower ePDU2, daisy-chain capable (CPS-MIB ePDU2)",
            "For older single ePDUs use cyberpower-epdu.yaml. Rows number across the chain; the ModuleIndex column says which PDU.")
    m.point("ePDU2GroupTotalPower", "group.power", "Group total power", "kW", 0.001, comment='"in watts"')
    m.point("ePDU2GroupTotalEnergy", "group.energy", "Group total energy", "kWh", 0.1, comment='"in tenths of kilowatt-hours"')
    m.table("pdus", "ePDU2DeviceStatusEntry", "ePDU2DeviceStatusIndex", [
        col("ePDU2DeviceStatusCurrentLoad", "pdu{1}.current", "{label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("ePDU2DeviceStatusPowerLoad", "pdu{1}.power", "{label} power", "kW", 0.001, comment='"in Watts"'),
        col("ePDU2DeviceStatusApparentPower", "pdu{1}.apparent_power", "{label} apparent power", "kVA", 0.001, comment='"in VoltAmps (VA)"'),
        col("ePDU2DeviceStatusPowerFactor", "pdu{1}.power_factor", "{label} power factor", "", 0.01, comment='"in hundredths"'),
        col("ePDU2DeviceStatusEnergy", "pdu{1}.energy", "{label} energy", "kWh", 0.1, comment='"in tenths of kilowatt-hours"'),
        col("ePDU2DeviceStatusLoadState", "pdu{1}.load_state", "{label} load state", type="enum"),
    ], label=(M, "ePDU2DeviceStatusName"))
    m.table("phases", "ePDU2PhaseStatusEntry", "ePDU2PhaseStatusIndex", [
        col("ePDU2PhaseStatusLoad", "phase{1}.current", "Phase {label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("ePDU2PhaseStatusVoltage", "phase{1}.voltage", "Phase {label} voltage", "V", 0.1, comment='"in tenths of Volts"'),
        col("ePDU2PhaseStatusPower", "phase{1}.power", "Phase {label} power", "kW", 0.001, comment='"in watts"'),
        col("ePDU2PhaseStatusApparentPower", "phase{1}.apparent_power", "Phase {label} apparent power", "kVA", 0.001),
        col("ePDU2PhaseStatusPowerFactor", "phase{1}.power_factor", "Phase {label} power factor", "", 0.01, comment='"in hundredths"'),
        col("ePDU2PhaseStatusLoadState", "phase{1}.load_state", "Phase {label} load state", type="enum"),
        col("ePDU2PhaseStatusLoadState", "phase{1}.overload", "Phase {label} overload", type="bool", true=["overload"]),
    ], label=(M, "ePDU2PhaseStatusNumber"))
    m.table("banks", "ePDU2BankStatusEntry", "ePDU2BankStatusIndex", [
        col("ePDU2BankStatusLoad", "bank{1}.current", "Bank {label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("ePDU2BankStatusLoadState", "bank{1}.load_state", "Bank {label} load state", type="enum"),
        col("ePDU2BankStatusLoadState", "bank{1}.overload", "Bank {label} overload", type="bool", true=["overload"]),
    ], label=(M, "ePDU2BankStatusNumber"))
    m.table("switched outlets", "ePDU2OutletSwitchedStatusEntry", "ePDU2OutletSwitchedStatusIndex", [
        col("ePDU2OutletSwitchedStatusState", "outlet{1}.on", "Outlet {label} on", type="bool", true=["outletStatusOn"]),
    ], label=(M, "ePDU2OutletSwitchedStatusName"))
    m.table("metered outlets", "ePDU2OutletMeteredStatusEntry", "ePDU2OutletMeteredStatusIndex", [
        col("ePDU2OutletMeteredStatusLoad", "outlet{1}.current", "Outlet {label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("ePDU2OutletMeteredStatusActivePower", "outlet{1}.power", "Outlet {label} power", "kW", 0.001, comment='"in watts"'),
        col("ePDU2OutletMeteredStatusEnergy", "outlet{1}.energy", "Outlet {label} energy", "kWh", 0.1, comment='"in tenths of kilowatt-hours"'),
    ], label=(M, "ePDU2OutletMeteredStatusName"))
    f = (M, "envir2TempUnit", [], "fahrenheit")
    m.table("temperature probes", "envir2TempEntry", "envir2TemperatureIndex", [
        col("envir2Temperature", "probe{1}.temperature", "Probe {1} temperature", "°C", 0.01, comment='"expressed in 1/100"', fahrenheit=f),
    ])
    m.table("humidity probes", "envir2HumidEntry", "envir2HumidityIndex", [
        col("envir2Humidity", "probe{1}.humidity", "Probe {1} humidity", "%", 0.01, comment='"relative humidity expressed in 1/100"'),
    ])
    return m


def cyberpower1():
    M = "CPS-MIB"
    m = Map(M, "CyberPower ePDU, single unit (CPS-MIB ePDU)",
            "The load table lists the phases first, then the banks; the PhaseNumber and BankNumber points say which a row is.")
    m.point("ePDUStatusInputVoltage", "input.voltage", "Input voltage", "V", 0.1, comment='"in 0.1 Volt"')
    m.point("envirTemperatureCelsius", "probe.temperature", "Probe temperature", "°C", 0.1, comment='"expressed in 1/10 Celsius"')
    m.point("envirHumidity", "probe.humidity", "Probe humidity", "%", comment='"expressed in persentage"')
    m.table("loads", "ePDULoadStatusEntry", "ePDULoadStatusIndex", [
        col("ePDULoadStatusLoad", "load{1}.current", "Load {1} current", "A", 0.1, comment='"measured in tenths of Amps"'),
        col("ePDULoadStatusVoltage", "load{1}.voltage", "Load {1} voltage", "V", 0.1, comment='"measured in 0.1 volts"'),
        col("ePDULoadStatusActivePower", "load{1}.power", "Load {1} power", "kW", 0.001, comment='"measured in watts"'),
        col("ePDULoadStatusApparentPower", "load{1}.apparent_power", "Load {1} apparent power", "kVA", 0.001, comment='"measured in VA"'),
        col("ePDULoadStatusPowerFactor", "load{1}.power_factor", "Load {1} power factor", "", 0.01, comment='"measured in hundredths"'),
        col("ePDULoadStatusEnergy", "load{1}.energy", "Load {1} energy", "kWh", 0.1, comment='"measured in 0.1 kilowatt-hours"'),
        col("ePDULoadStatusLoadState", "load{1}.load_state", "Load {1} state", type="enum"),
        col("ePDULoadStatusPhaseNumber", "load{1}.phase", "Load {1} phase number"),
        col("ePDULoadStatusBankNumber", "load{1}.bank", "Load {1} bank number (0 on phase rows)"),
    ])
    m.table("outlets", "ePDUOutletStatusEntry", "ePDUOutletStatusIndex", [
        col("ePDUOutletStatusOutletState", "outlet{1}.on", "Outlet {label} on", type="bool", true=["outletStatusOn"]),
        col("ePDUOutletStatusLoad", "outlet{1}.current", "Outlet {label} current", "A", 0.1, comment='"in tenths of Amps"'),
        col("ePDUOutletStatusActivePower", "outlet{1}.power", "Outlet {label} power", "kW", 0.001, comment='"in watts"'),
        col("ePDUOutletStatusEnergy", "outlet{1}.energy", "Outlet {label} energy", "kWh", 0.1, comment='"in tenths of kilowatt-hours"'),
    ], label=(M, "ePDUOutletStatusOutletName"))
    return m


HEADER = """# %s rack PDU over SNMP. Generated by tools/gen_pdu_maps.py from the
# vendor's MIB, compiled with pysmi: every OID, column and enumeration comes
# from the compiled MIB; units and scales follow the DESCRIPTION or UNITS
# clause quoted next to each column. Powers are in kW, energies in kWh.
# Tables are walked when the device connects. Not tested on a device.
"""

if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit(__doc__)
    out = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "deploy", "maps", "snmp")
    for fn, (vendor, path) in [
        (apc, ("APC/Schneider", "apc-rpdu2.yaml")),
        (eaton, ("Eaton", "eaton-epdu.yaml")),
        (raritan, ("Raritan", "raritan-px.yaml")),
        (sentry, ("Server Technology", "servertech-sentry4.yaml")),
        (vertiv, ("Vertiv/Geist", "vertiv-geist-v5.yaml")),
        (cyberpower, ("CyberPower", "cyberpower-epdu2.yaml")),
        (cyberpower1, ("CyberPower", "cyberpower-epdu.yaml")),
    ]:
        fn().write(os.path.join(out, path), HEADER % vendor)
        print("wrote", path)
