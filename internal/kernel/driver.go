package kernel

import "fmt"

// DriverSpec describes a character-device module to scaffold.
type DriverSpec struct {
	ModuleName  string
	Author      string
	License     string
	Description string
	DeviceName  string
}

// DefaultDriverSpec fills in a spec for the given module name.
func DefaultDriverSpec(name string) DriverSpec {
	if name == "" {
		name = "chardev"
	}
	return DriverSpec{ModuleName: name, Author: "vmgen", License: "GPL",
		Description: "Character device driver (scaffold)", DeviceName: name}
}

// GenerateDriverC generates an idiomatic, production-ready Linux character device driver source file.
func GenerateDriverC(spec DriverSpec) string {
	return fmt.Sprintf(`// %s.c - %s
// Author: %s
// License: %s

#include <linux/init.h>
#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/fs.h>
#include <linux/uaccess.h>
#include <linux/cdev.h>
#include <linux/device.h>
#include <linux/version.h>

#define DEVICE_NAME "%s"
#define CLASS_NAME  "%s_class"
#define BUFFER_SIZE 1024

MODULE_LICENSE("%s");
MODULE_AUTHOR("%s");
MODULE_DESCRIPTION("%s");
MODULE_VERSION("1.0");

static int major_number;
static char message[BUFFER_SIZE] = {0};
static short size_of_message;
static int number_opens = 0;
static struct class*  chardev_class  = NULL;
static struct device* chardev_device = NULL;

static int     dev_open(struct inode *, struct file *);
static int     dev_release(struct inode *, struct file *);
static ssize_t dev_read(struct file *, char __user *, size_t, loff_t *);
static ssize_t dev_write(struct file *, const char __user *, size_t, loff_t *);

static const struct file_operations fops = {
    .owner = THIS_MODULE,
    .open = dev_open,
    .read = dev_read,
    .write = dev_write,
    .release = dev_release,
};

static int __init %s_init(void) {
    pr_info("%%s: Initializing kernel character device module\n", DEVICE_NAME);

    major_number = register_chrdev(0, DEVICE_NAME, &fops);
    if (major_number < 0) {
        pr_alert("%%s: Failed to register a major number\n", DEVICE_NAME);
        return major_number;
    }
    pr_info("%%s: Registered correctly with major number %%d\n", DEVICE_NAME, major_number);

#if LINUX_VERSION_CODE >= KERNEL_VERSION(6, 4, 0)
    chardev_class = class_create(CLASS_NAME);
#else
    chardev_class = class_create(THIS_MODULE, CLASS_NAME);
#endif
    if (IS_ERR(chardev_class)) {
        unregister_chrdev(major_number, DEVICE_NAME);
        pr_alert("%%s: Failed to register device class\n", DEVICE_NAME);
        return PTR_ERR(chardev_class);
    }

    chardev_device = device_create(chardev_class, NULL, MKDEV(major_number, 0), NULL, DEVICE_NAME);
    if (IS_ERR(chardev_device)) {
        class_destroy(chardev_class);
        unregister_chrdev(major_number, DEVICE_NAME);
        pr_alert("%%s: Failed to create device\n", DEVICE_NAME);
        return PTR_ERR(chardev_device);
    }

    pr_info("%%s: Device class created successfully /dev/%%s\n", DEVICE_NAME, DEVICE_NAME);
    return 0;
}

static void __exit %s_exit(void) {
    device_destroy(chardev_class, MKDEV(major_number, 0));
    class_destroy(chardev_class); /* also unregisters it */
    unregister_chrdev(major_number, DEVICE_NAME);
    pr_info("%%s: Goodbye from the kernel world!\n", DEVICE_NAME);
}

static int dev_open(struct inode *inodep, struct file *filep) {
    number_opens++;
    pr_info("%%s: Device opened %%d times\n", DEVICE_NAME, number_opens);
    return 0;
}

static ssize_t dev_read(struct file *filep, char __user *buffer, size_t len, loff_t *offset) {
    int error_count = 0;
    if (*offset > 0) return 0;

    error_count = copy_to_user(buffer, message, size_of_message);
    if (error_count == 0) {
        *offset = size_of_message;
        pr_info("%%s: Sent %%d characters to the user\n", DEVICE_NAME, size_of_message);
        return size_of_message;
    } else {
        pr_err("%%s: Failed to send %%d characters to the user\n", DEVICE_NAME, error_count);
        return -EFAULT;
    }
}

static ssize_t dev_write(struct file *filep, const char __user *buffer, size_t len, loff_t *offset) {
    if (len > BUFFER_SIZE - 1) len = BUFFER_SIZE - 1;
    if (copy_from_user(message, buffer, len)) return -EFAULT;
    message[len] = '\0';
    size_of_message = len;
    pr_info("%%s: Received %%zu characters from the user\n", DEVICE_NAME, len);
    return len;
}

static int dev_release(struct inode *inodep, struct file *filep) {
    pr_info("%%s: Device successfully closed\n", DEVICE_NAME);
    return 0;
}

module_init(%s_init);
module_exit(%s_exit);
`,
		spec.ModuleName, spec.Description, spec.Author, spec.License,
		spec.DeviceName, spec.ModuleName,
		spec.License, spec.Author, spec.Description,
		spec.ModuleName, spec.ModuleName,
		spec.ModuleName, spec.ModuleName,
	)
}

// GenerateDriverMakefile builds the module against a kernel build directory
// (KBUILD) for the chosen board, so the same Makefile cross-compiles.
func GenerateDriverMakefile(spec DriverSpec, b Board) string {
	return fmt.Sprintf(`obj-m += %s.o

ARCH          ?= %s
CROSS_COMPILE ?= %s
KBUILD        ?= $(CURDIR)/../../.kbuild/%s

default:
	$(MAKE) -C $(KBUILD) M=$(CURDIR) ARCH=$(ARCH) CROSS_COMPILE=$(CROSS_COMPILE) modules

clean:
	$(MAKE) -C $(KBUILD) M=$(CURDIR) ARCH=$(ARCH) CROSS_COMPILE=$(CROSS_COMPILE) clean
`, spec.ModuleName, b.KArch, b.Cross, b.Name)
}
