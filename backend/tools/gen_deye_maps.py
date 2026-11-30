#!/usr/bin/env python3
"""Generates the Deye register maps in deploy/maps/deye.

    python3 tools/gen_deye_maps.py

The register layouts come from evcc's Deye templates (MIT) and
kellerza/sunsynk's three-phase definitions (Apache-2.0), at the commits
named in each map. Edit this script, not the maps, and regenerate.
"""
import os

os.chdir(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "deploy", "maps", "deye"))

EVCC = "evcc-io/evcc templates/definition/meter/deye-hybrid-3p.yaml (MIT), commit 0a9f9f94"
SUNSYNK = "kellerza/sunsynk src/sunsynk/definitions/three_phase_{common,lv,hv}.py (Apache-2.0), commit 49efe3f4"
EVCC1 = "evcc-io/evcc templates/definition/meter/deye-storage.yaml and deye-string.yaml (MIT), commit 0a9f9f94"


def ref(addr):
    return 40001 + addr


def pt(q, name, unit, addr, typ="uint16", scale=None, offset=None, extra=None):
    s = "  - quantity: %s\n    name: %s\n" % (q, name)
    if unit:
        s += '    unit: "%s"\n' % unit if unit == "%" else "    unit: %s\n" % unit
    s += "    register: %d # %d\n    type: %s\n" % (ref(addr), addr, typ)
    if scale is not None:
        s += "    scale: %s\n" % scale
    if offset is not None:
        s += "    offset: %s\n" % offset
    if extra:
        s += extra
    return s


def w(addr, value, note):
    if isinstance(value, str):
        value = '"%s"' % value
    return '      - { register: %d, value: %s, note: "%d %s" }\n' % (ref(addr), value, addr, note)


def three_phase(variant):
    lv = variant == "lv"
    hv_old = variant == "hv-pre1098"
    energy = 0.1 if (lv or hv_old) else 1  # evcc: scale 0.1 if LV or not firmware1098
    pv = 0.001 if lv else 0.01  # W -> kW; evcc multiplies by 10 on HV
    bat = -0.001 if lv else -0.01  # evcc: x10 on HV; sign flipped, see below
    vbat = 0.01 if lv else 0.1  # sunsynk: LV 0.01 V, HV 0.1 V
    label = {
        "lv": "low-voltage (48 V) battery",
        "hv": "high-voltage battery, firmware 1098 or newer",
        "hv-pre1098": "high-voltage battery, firmware before 1098",
    }[variant]
    bms = (", and the BMS block 210-229 that a\n# Pylontech or other CAN battery reports through the inverter" if lv else
           ", the BMS block 210-229 that a Pylontech\n# Force H or other CAN battery reports through the inverter, and the fault words\n# 555-558 as sunsynk's HVFaultSensor decodes them: fault code n is bit (n-1) % 16\n# of register 555 + (n-1) // 16")
    fam = "LP3" if lv else "HP3"
    out = """# Deye (and Sunsynk) three-phase hybrid inverter, %s.
#
# Registers from %s
# (grid, PV, battery power, energies, SOC, Max Sell Power and the battery mode
# sequences) and %s
# (battery voltage, current and temperature%s).
# Addresses are holding registers; the comment after each is the zero-based
# address both sources use. 32-bit energies have the low word first.
#
# Signs follow dc-ems: grid power positive while importing, battery power and
# current positive while charging. The inverter reports battery power positive
# while discharging (evcc reads register 590 that way), so the scale is
# negative.
model: Deye SUN-*K-SG0*%s three-phase hybrid (%s)
source: "%s; %s"
note: Battery 2 (registers 589, 593-596) is not mapped; add it for a second battery bank.
word_order: low_first
params:
  minsoc:
    description: Lowest state of charge, in %%, that normal and hold modes keep (evcc example 25). Required.
  maxsoc:
    description: State of charge, in %%, that grid charging stops at (evcc example 95). Required.
  maxdischargecurrent:
    default: 100
    description: Battery discharge current limit, in A, for normal and charge modes (evcc default).
  gridchargecurrent:
    default: 60
    description: Battery charge current, in A, from the grid in charge mode (evcc default).
  maxacpower:
    description: The inverter's rated AC power, in W, the upper limit of grid.max_sell_power. Required.
points:
""" % (label, EVCC, SUNSYNK, bms, fam, variant, EVCC, SUNSYNK)
    out += pt("grid.power", "Grid power (import positive)", "kW", 625, "int16", 0.001)
    out += pt("grid.import_energy", "Grid energy bought", "kWh", 522, "uint32", energy)
    out += pt("grid.export_energy", "Grid energy sold", "kWh", 524, "uint32", energy)
    for i, a in enumerate((613, 614, 615), 1):
        out += pt("grid.current_l%d" % i, "Grid current L%d" % i, "A", a, "int16", 0.01)
    for i, a in enumerate((598, 599, 600), 1):
        out += pt("grid.voltage_l%d" % i, "Grid voltage L%d" % i, "V", a, "uint16", 0.1)
    for i, a in enumerate((672, 673, 674, 675), 1):
        out += pt("pv.power_%d" % i, "PV%d input power" % i, "kW", a, "uint16", pv)
    out += pt("pv.energy", "PV energy", "kWh", 534, "uint32", energy)
    out += pt("gen.power", "GEN port power (low word)", "kW", 667, "int16", 0.001)
    out += pt("battery.power", "Battery power (charging positive)", "kW", 590, "int16", bat)
    out += pt("battery.soc", "Battery state of charge", "%", 588)
    out += pt("battery.voltage", "Battery voltage", "V", 587, "uint16", vbat)
    out += pt("battery.current", "Battery current (charging positive)", "A", 591, "int16", -0.01)
    out += pt("battery.temperature", "Battery temperature", "°C", 586, "uint16", 0.1, -100)
    out += pt("battery.discharge_energy", "Battery energy discharged", "kWh", 518, "uint32", energy)
    out += pt("battery.charge_energy", "Battery energy charged", "kWh", 516, "uint32", energy)
    # three_phase_common.py defines 210-220; three_phase_hv.py overrides the
    # factors of 210, 211, 215 and 216 to 0.1 for HV batteries.
    bv = 0.01 if lv else 0.1
    out += pt("bms.charge_voltage", "BMS charging voltage", "V", 210, "uint16", bv)
    out += pt("bms.discharge_voltage", "BMS discharging voltage", "V", 211, "uint16", bv)
    out += pt("bms.charge_current_limit", "BMS charging current limit", "A", 212)
    out += pt("bms.discharge_current_limit", "BMS discharging current limit", "A", 213)
    out += pt("bms.soc", "BMS state of charge", "%", 214)
    out += pt("bms.voltage", "BMS voltage", "V", 215, "uint16", bv)
    out += pt("bms.current", "BMS current", "A", 216, "uint16", bv)
    out += pt("bms.temperature", "BMS temperature", "°C", 217, "uint16", 0.1, -100)
    out += pt("bms.max_charge_current", "BMS maximum charging current", "A", 218)
    out += pt("bms.max_discharge_current", "BMS maximum discharging current", "A", 219)
    out += pt("bms.alarm_flag", "BMS alarm flag", "", 220)
    if lv:
        out += pt("bms.manufacturer", "Battery manufacturer code (1 = PYLON)", "", 229)
    else:
        # three_phase_hv.py
        out += pt("bms.fault_flag", "BMS fault flag", "", 221)
        out += pt("bms.soh", "BMS state of health", "%", 224)
        out += pt("bms.rated_capacity", "BMS rated capacity", "Ah", 226)
        out += pt("bms.manufacturer", "HV battery manufacturer code (1 = PYLON_HV)", "", 229)
        for i in range(4):
            out += pt("fault.word%d" % (i + 1), "Fault word %d (codes F%02d-F%02d)" % (i + 1, 16 * i + 1, 16 * i + 16), "", 555 + i)
        # sunsynk HVFaultSensor names, for the faults that matter to the DC
        # bus, the battery and the grid connection.
        faults = [
            (2, "dc_insulation_permanent", "DC insulation impedance permanent fault (F02)"),
            (3, "dc_leakage", "DC leakage current fault (F03)"),
            (4, "ground_gfdi", "Ground fault GFDI (F04)"),
            (16, "dc_ground_leakage", "DC ground leakage current fault (F16)"),
            (23, "ac_leakage", "AC leakage current transient over current (F23)"),
            (24, "dc_insulation", "DC insulation impedance (F24)"),
            (27, "dc_end_insulation", "DC end insulation error (F27)"),
            (35, "no_grid", "No AC grid (F35)"),
            (46, "battery1", "Battery 1 fault (F46)"),
            (52, "dc_voltage_high", "DC voltage too high (F52)"),
            (53, "dc_voltage_low", "DC voltage too low (F53)"),
            (54, "battery1_voltage_high", "Battery 1 voltage high (F54)"),
            (56, "battery1_voltage_low", "Battery 1 voltage low (F56)"),
            (58, "bms_comm_lost", "BMS communication lost (F58)"),
            (63, "arc", "Arc fault (F63)"),
            (64, "heat_sink_temperature", "Heat sink temperature failure (F64)"),
        ]
        for code, q, name in faults:
            reg, bit = 555 + (code - 1) // 16, (code - 1) % 16
            out += "  - quantity: fault.%s\n    name: %s\n    register: %d # %d bit %d\n    type: bool\n    bit: %d\n" % (q, name, ref(reg), reg, bit, bit)
    sell = 1 if lv else 10
    out += pt("grid.max_sell_power", "Max Sell Power (feed-in limit)", "W", 143, "uint16", sell,
              extra='    writable: true\n    min: 0\n    max: "${maxacpower}"\n')
    out += """derived:
  - quantity: pv.power
    name: PV power
    unit: kW
    sum: [pv.power_1, pv.power_2, pv.power_3, pv.power_4]
commands:
"""
    progs = "".join(w(166 + i, "${minsoc}", "Program %d SOC" % (i + 1)) for i in range(6))
    out += "  - action: battery.mode.normal\n    description: Normal operation within the time-of-use program, discharging down to minsoc (evcc battery mode 1).\n    min_role: maintenance\n    writes:\n"
    out += w(127, "${minsoc}", "Battery Grid Charging Start") + progs + w(130, 1, "Battery Grid Charging on") + w(146, 255, "Time of Use on, every day") + w(109, "${maxdischargecurrent}", "Battery Max Discharging Current")
    out += "  - action: battery.mode.hold\n    description: Keep the battery from discharging (evcc battery mode 2).\n    min_role: maintenance\n    writes:\n"
    out += w(127, "${minsoc}", "Battery Grid Charging Start") + progs + w(146, 255, "Time of Use on, every day") + w(109, 0, "Battery Max Discharging Current")
    out += "  - action: battery.mode.charge\n    description: Charge the battery from the grid up to maxsoc (evcc battery mode 3).\n    min_role: maintenance\n    writes:\n"
    out += w(128, "${gridchargecurrent}", "Battery Grid Charging Current") + w(127, "${maxsoc}", "Battery Grid Charging Start (SOC target)") + w(130, 1, "Battery Grid Charging on") + w(146, 0, "Time of Use off") + w(109, "${maxdischargecurrent}", "Battery Max Discharging Current")
    return out


for v in ("lv", "hv", "hv-pre1098"):
    open("deye-hybrid-3p-%s.yaml" % v, "w").write(three_phase(v))

one = """# Deye (and Sunsynk) single-phase hybrid inverter.
#
# Registers from %s.
# 32-bit energies have the low word first. The grid energy bought is split over
# registers 78 and 80, which are not adjacent, and is not mapped.
# Signs follow dc-ems: grid positive while importing, battery positive while
# charging (the inverter reports discharge positive, hence the negative scale).
model: Deye SUN-*K-SG0*LP1 single-phase hybrid
source: "%s"
word_order: low_first
points:
""" % (EVCC1, EVCC1)
one += pt("grid.power", "Grid power (import positive)", "kW", 169, "int16", 0.001)
one += pt("grid.export_energy", "Grid energy sold", "kWh", 81, "uint32", 0.1)
for i, a in enumerate((186, 187, 188, 189), 1):
    one += pt("pv.power_%d" % i, "PV%d input power" % i, "kW", a, "uint16", 0.001)
one += pt("pv.energy", "PV energy", "kWh", 96, "uint32", 0.1)
one += pt("battery.power", "Battery power (charging positive)", "kW", 190, "int16", -0.001)
one += pt("battery.soc", "Battery state of charge", "%", 184)
one += pt("battery.discharge_energy", "Battery energy discharged", "kWh", 74, "uint32", 0.1)
one += pt("battery.charge_energy", "Battery energy charged", "kWh", 72, "uint32", 0.1)
one += """derived:
  - quantity: pv.power
    name: PV power
    unit: kW
    sum: [pv.power_1, pv.power_2, pv.power_3, pv.power_4]
"""
open("deye-hybrid-1p.yaml", "w").write(one)

st = """# Deye (and Sunsynk) string (PV-only) inverter.
#
# Registers from %s. 32-bit values have the low word first.
model: Deye SUN-*K-G string inverter
source: "%s"
word_order: low_first
points:
""" % (EVCC1, EVCC1)
st += pt("pv.power", "PV power (AC output)", "kW", 86, "uint32", 0.0001)
st += pt("pv.energy", "PV energy", "kWh", 63, "uint32", 0.1)
open("deye-string.yaml", "w").write(st)
