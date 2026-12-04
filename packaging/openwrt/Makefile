include $(TOPDIR)/rules.mk

PKG_NAME:=croon-server
PKG_VERSION:=$(CROON_VERSION)
PKG_RELEASE:=1
PKG_BUILD_DIR:=$(BUILD_DIR)/$(PKG_NAME)-$(PKG_VERSION)

include $(INCLUDE_DIR)/package.mk

define Package/croon-server
  SECTION:=multimedia
  CATEGORY:=Multimedia
  TITLE:=Croon audio library server
  URL:=https://github.com/sliencio/croon_server
  USERID:=croon:croon
  EXTRA_DEPENDS:=ca-bundle
endef

define Package/croon-server/conffiles
/etc/config/croon
endef

define Build/Prepare
	$(INSTALL_DIR) $(PKG_BUILD_DIR)
endef

define Build/Configure
endef

define Build/Compile
endef

define Package/croon-server/install
	$(INSTALL_DIR) $(1)/usr/bin $(1)/etc/init.d $(1)/etc/config $(1)/lib/upgrade/keep.d
	$(INSTALL_BIN) ./files/croon-server $(1)/usr/bin/croon-server
	$(INSTALL_BIN) ./files/croon.init $(1)/etc/init.d/croon
	$(INSTALL_CONF) ./files/croon.config $(1)/etc/config/croon
	$(INSTALL_DATA) ./files/croon.keep $(1)/lib/upgrade/keep.d/croon
endef

$(eval $(call BuildPackage,croon-server))
