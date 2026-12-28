"""Tests for netlist_summary.py — run: python3 -m unittest discover -s hardware/scripts"""
import os
import tempfile
import unittest

import netlist_summary as ns

FIXTURE = os.path.join(os.path.dirname(__file__), "testdata", "netlist.xml")


class NetlistSummaryTest(unittest.TestCase):
    def setUp(self):
        self.comps, self.nets = ns.load(FIXTURE)

    def test_summary_lists_parts_and_flags_missing_mpn(self):
        text = ns.summary(self.comps, self.nets)
        self.assertIn("# 4 components, 6 nets", text)
        self.assertIn("missing MPN: R10", text)          # TP1 is exempt (test point)
        self.assertNotIn("TP1,", text.split("missing MPN:")[1].splitlines()[0])

    def test_summary_flags_single_node_nets(self):
        text = ns.summary(self.comps, self.nets)
        self.assertIn("single-node nets (unconnected?): /BATT_NTC, /KEEP_ALIVE", text)

    def test_pin_table_and_esp32s3_rules(self):
        text = ns.pins(self.comps, self.nets)
        self.assertIn("7 | GPIO4 | SOS_DRIVER", text)
        self.assertIn("GPIO18 (BATT_NTC) is analog but not on ADC1", text)
        self.assertIn("GPIO40 (TAMPER) must wake from deep sleep", text)
        self.assertIn("GPIO35 (KEEP_ALIVE) is reserved by octal PSRAM", text)
        self.assertNotIn("GPIO4 (SOS_DRIVER)", text)    # valid pin, no complaint
        self.assertNotIn("GPIO2 (VIN_SENSE)", text)

    def test_gpio_parsing(self):
        self.assertEqual(ns.gpio_of("GPIO04"), 4)
        self.assertEqual(ns.gpio_of("IO35"), 35)
        self.assertIsNone(ns.gpio_of("GND"))

    def test_no_mcu_role(self):
        comps = [c for c in self.comps if c["ref"] != "J5"]
        self.assertIn("Role=MCU", ns.pins(comps, self.nets))

    def test_rev_r_pin_rules_spi_flash_and_acc_int(self):
        xml = """<?xml version="1.0" encoding="utf-8"?>
<export version="E">
  <components>
    <comp ref="U1">
      <value>ESP32-S3-MINI-1-N8</value>
      <footprint>RF_Module:ESP32-S3-MINI-1</footprint>
      <fields>
        <field name="MPN">ESP32-S3-MINI-1-N8</field>
        <field name="Role">MCU</field>
      </fields>
    </comp>
  </components>
  <nets>
    <net code="1" name="/VBUS_SENSE"><node ref="U1" pin="1" pinfunction="IO1" pintype="bidirectional"/></net>
    <net code="2" name="/IGN_ON"><node ref="U1" pin="2" pinfunction="IO2" pintype="bidirectional"/></net>
    <net code="3" name="/ACC_INT"><node ref="U1" pin="7" pinfunction="IO7" pintype="bidirectional"/></net>
    <net code="4" name="/R300_EN"><node ref="U1" pin="26" pinfunction="IO26" pintype="bidirectional"/></net>
    <net code="5" name="/RFSW_V1"><node ref="U1" pin="15" pinfunction="IO15" pintype="bidirectional"/></net>
    <net code="6" name="/RFSW_V2"><node ref="U1" pin="16" pinfunction="IO16" pintype="bidirectional"/></net>
    <net code="7" name="/TAMPER"><node ref="U1" pin="39" pinfunction="IO39" pintype="bidirectional"/></net>
  </nets>
</export>
"""
        with tempfile.NamedTemporaryFile("w", suffix=".xml", delete=False) as tf:
            tf.write(xml)
            path = tf.name
        try:
            comps, nets = ns.load(path)
        finally:
            os.unlink(path)
        text = ns.pins(comps, nets)
        self.assertIn("GPIO26 (R300_EN) is reserved by internal SPI flash (GPIO 26–32)", text)
        self.assertIn("GPIO39 (TAMPER) must wake from deep sleep", text)
        self.assertNotIn("GPIO1 (VBUS_SENSE)", text)
        self.assertNotIn("GPIO2 (IGN_ON)", text)
        self.assertNotIn("GPIO7 (ACC_INT)", text)
        self.assertNotIn("GPIO15 (RFSW_V1)", text)
        self.assertNotIn("GPIO16 (RFSW_V2)", text)

    def test_rev_r_acc_int_off_rtc_flagged(self):
        xml = """<?xml version="1.0" encoding="utf-8"?>
<export version="E">
  <components>
    <comp ref="U1">
      <value>ESP32-S3-MINI-1-N8</value>
      <footprint>RF_Module:ESP32-S3-MINI-1</footprint>
      <fields>
        <field name="MPN">ESP32-S3-MINI-1-N8</field>
        <field name="Role">MCU</field>
      </fields>
    </comp>
  </components>
  <nets>
    <net code="1" name="/ACC_INT"><node ref="U1" pin="38" pinfunction="IO38" pintype="bidirectional"/></net>
    <net code="2" name="/SPI_BAD"><node ref="U1" pin="32" pinfunction="IO32" pintype="bidirectional"/></net>
  </nets>
</export>
"""
        with tempfile.NamedTemporaryFile("w", suffix=".xml", delete=False) as tf:
            tf.write(xml)
            path = tf.name
        try:
            comps, nets = ns.load(path)
        finally:
            os.unlink(path)
        text = ns.pins(comps, nets)
        self.assertIn("GPIO38 (ACC_INT) must wake from deep sleep", text)
        self.assertIn("GPIO32 (SPI_BAD) is reserved by internal SPI flash (GPIO 26–32)", text)


if __name__ == "__main__":
    unittest.main()
